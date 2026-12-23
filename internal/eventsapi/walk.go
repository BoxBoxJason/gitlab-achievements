package eventsapi

import (
	"context"
	"fmt"
	"iter"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

const (
	// PageSize is how many records each API page carries; GitLab caps
	// per_page at 100.
	PageSize = 100
	// KeysetPagination requests keyset pagination where supported.
	KeysetPagination = "keyset"

	sortAscending  = "asc"
	sortDescending = "desc"
)

// Reader lists the projects of an instance and their activity, satisfied by
// *gitlabclient.ReadClient.
type Reader interface {
	ListProjects(opt *gitlab.ListProjectsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Project, error]
	ListProjectVisibleEvents(pid any, opt *gitlab.ListProjectVisibleEventsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.ProjectEvent, error]
	ListProjectPipelinesWithUser(fullPath string, projectID int64, filter *gitlabclient.PipelineFilter, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Pipeline, error]
	ListProjectMergeRequests(pid any, opt *gitlab.ListProjectMergeRequestsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.BasicMergeRequest, error]
	ListReleases(pid any, opt *gitlab.ListReleasesOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Release, error]
	LastPipelineOutcomes(pid any, ref string, beforeIDs []int64, options ...gitlab.RequestOptionFunc) (map[int64]gitlab.BuildStateValue, error)
}

// Walk reads one project's activity from Since up to Until, a zero bound
// being no bound, and hands it to Handle record by record.
type Walk struct {
	Since time.Time
	Until time.Time
	// EventsFrom is the date Events starts at. The zero value starts at the
	// first event.
	EventsFrom time.Time
	Read       Reader
	// Commits credits pushers with the commits they authored. Nil credits
	// no commits.
	Commits CommitAuthorship
	// Actors skips commit lookups for pushers it excludes. Nil looks up
	// every pusher.
	Actors ActorFilter
	// Handle receives the activities of one record, possibly none, and when
	// it happened, zero when GitLab reported no date.
	Handle func(ctx context.Context, occurredAt time.Time, activities []activity.Event) error
	// Path is the project's path, which wiki page keys use.
	Path      string
	ProjectID int64
	// NewestFirst lists merge requests and releases by descending creation
	// time instead of ascending.
	NewestFirst bool
}

// Events reads the project's events, oldest first. The day-granular after
// filter is exclusive, so it is set a day before EventsFrom.
//
// Proof: BACK-3, BACK-4 in _proofs/Proofs/Sync/Backfill.lean.
// Proof: REC-5, REC-6 in _proofs/Proofs/Sync/Reconcile.lean.
func (w *Walk) Events(ctx context.Context) error {
	opt := &gitlab.ListProjectVisibleEventsOptions{
		ListOptions: gitlab.ListOptions{Pagination: KeysetPagination, PerPage: PageSize, Sort: sortAscending},
	}

	if !w.EventsFrom.IsZero() {
		after := gitlab.ISOTime(w.EventsFrom.UTC().AddDate(0, 0, -1))
		opt.After = &after
	}

	for event, err := range w.Read.ListProjectVisibleEvents(w.ProjectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list events for project %d: %w", w.ProjectID, err)
		}

		occurredAt := ParseEventTime(event.CreatedAt)
		if w.beforeSince(occurredAt) || w.AfterUntil(occurredAt) {
			continue
		}

		commits, commitsErr := IncludedAuthoredCommits(ctx, w.Commits, w.Actors, event)
		if commitsErr != nil {
			return fmt.Errorf("project %d: failed to credit the commits of event %d: %w", w.ProjectID, event.ID, commitsErr)
		}

		activities := append(NormalizeProjectEvent(event), NormalizeWikiPageEvent(event, w.Path)...)

		err = w.Handle(ctx, occurredAt, append(activities, commits...))
		if err != nil {
			return err
		}
	}

	return nil
}

// MergeRequests reads the project's merge requests merged in the window, to
// credit their authors.
func (w *Walk) MergeRequests(ctx context.Context) error {
	opt := &gitlab.ListProjectMergeRequestsOptions{
		ListOptions: gitlab.ListOptions{PerPage: PageSize},
		State:       new("merged"),
		OrderBy:     new("created_at"),
		Sort:        new(w.sort()),
	}

	// Merged since the floor implies updated since it.
	if !w.Since.IsZero() {
		opt.UpdatedAfter = &w.Since
	}

	for merged, err := range w.Read.ListProjectMergeRequests(w.ProjectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list merge requests for project %d: %w", w.ProjectID, err)
		}

		if merged.MergedAt == nil || w.beforeSince(*merged.MergedAt) || w.AfterUntil(*merged.MergedAt) {
			continue
		}

		err = w.Handle(ctx, *merged.MergedAt, NormalizeMergedMergeRequest(merged))
		if err != nil {
			return err
		}
	}

	return nil
}

// Releases reads the project's releases created in the window. Listed newest
// first, they are read no further than the first one before the window.
func (w *Walk) Releases(ctx context.Context) error {
	opt := &gitlab.ListReleasesOptions{
		ListOptions: gitlab.ListOptions{PerPage: PageSize},
		OrderBy:     new("created_at"),
		Sort:        new(w.sort()),
	}

	for release, err := range w.Read.ListReleases(w.ProjectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list releases for project %d: %w", w.ProjectID, err)
		}

		createdAt := TimeOrZero(release.CreatedAt)
		if w.beforeSince(createdAt) {
			if w.NewestFirst {
				break
			}

			continue
		}

		if w.AfterUntil(createdAt) {
			continue
		}

		err = w.Handle(ctx, createdAt, NormalizeRelease(w.ProjectID, release))
		if err != nil {
			return err
		}
	}

	return nil
}

// AfterUntil reports whether a dated record happened at or after the end of
// the window.
func (w *Walk) AfterUntil(occurredAt time.Time) bool {
	return !w.Until.IsZero() && !occurredAt.IsZero() && !occurredAt.Before(w.Until)
}

// sort returns the direction merge requests and releases are listed in.
func (w *Walk) sort() string {
	if w.NewestFirst {
		return sortDescending
	}

	return sortAscending
}

// beforeSince reports whether a dated record predates the window.
func (w *Walk) beforeSince(occurredAt time.Time) bool {
	return !occurredAt.IsZero() && occurredAt.Before(w.Since)
}
