// Package backfill walks a GitLab instance's history once, so earlier
// activity earns achievements.
//
// Projects are listed in ascending ID order and walked several at a time.
// Each one's history is read from the Events, merge requests and releases
// REST APIs and the GraphQL pipelines listing, normalized by the eventsapi
// package and handed to an activity.Processor. Progress is persisted as the
// walk goes (see progress.go), so an interrupted run resumes, and a
// completed run is not repeated.
package backfill

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

const (
	// pageSize is how many records each API page carries.
	pageSize = 100
	// keysetPagination requests keyset pagination where supported.
	keysetPagination = "keyset"
	// progressFlushRecords is how many records may be processed between two
	// cursor writes.
	progressFlushRecords = 200
	// processAttempts is how many times an activity is handed to the
	// processor before its failure stops the walk.
	processAttempts = 3
	// processRetryDelay is the pause before the second attempt, doubled
	// before each further one.
	processRetryDelay = 50 * time.Millisecond
)

// historyReader is the subset of gitlabclient.ReadClient the walk needs.
type historyReader interface {
	ListProjects(opt *gitlab.ListProjectsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Project, error]
	ListProjectVisibleEvents(pid any, opt *gitlab.ListProjectVisibleEventsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.ProjectEvent, error]
	ListProjectPipelinesWithUser(fullPath string, projectID int64, filter *gitlabclient.PipelineFilter, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Pipeline, error]
	ListProjectMergeRequests(pid any, opt *gitlab.ListProjectMergeRequestsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.BasicMergeRequest, error]
	ListReleases(pid any, opt *gitlab.ListReleasesOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Release, error]
	LastPipelineOutcomes(pid any, ref string, beforeIDs []int64, options ...gitlab.RequestOptionFunc) (map[int64]gitlab.BuildStateValue, error)
}

// Options tunes a backfill run.
type Options struct {
	// Commits credits pushers with the commits they authored. Nil credits
	// no commits.
	Commits eventsapi.CommitAuthorship
	// Actors skips commit lookups for pushers it excludes. Nil looks up
	// every pusher.
	Actors eventsapi.ActorFilter
	// Since bounds how far back the walk reaches. The zero value walks the
	// full history.
	Since time.Time
	// Until bounds how recent the walk reaches; activity at or after it is
	// left to live ingestion. The zero value imposes no ceiling.
	Until time.Time
	// Concurrency is how many projects are walked at once. Values below 1
	// walk one at a time.
	Concurrency int
	// Force walks history again despite a completion watermark, starting
	// from the beginning rather than a saved cursor.
	Force bool
}

// Report summarizes what a run did.
type Report struct {
	// CompletedAt is when the walk finished; for an AlreadyComplete
	// report, when the earlier walk finished.
	CompletedAt time.Time
	// Projects counts projects walked to completion in this run.
	Projects int
	// ProjectsSkipped counts projects that are not group-owned, cannot be
	// read, or vanished mid-walk.
	ProjectsSkipped int
	// Events counts Events API records processed.
	Events int
	// Pipelines counts pipelines processed.
	Pipelines int
	// MergeRequests counts merged merge requests processed.
	MergeRequests int
	// Releases counts releases processed.
	Releases int
	// Resumed reports whether the run picked up a saved cursor rather than
	// starting from the beginning of the instance.
	Resumed bool
	// AlreadyComplete reports that the run did nothing because history had
	// already been walked end to end.
	AlreadyComplete bool
}

// Run walks the instance's history and feeds it to processor. It is a no-op
// when a previous run completed, unless Options.Force is set. An
// interrupted run returns its error with the cursor persisted.
func Run(ctx context.Context, read historyReader, conn *gorm.DB, processor activity.Processor, opts *Options) (*Report, error) {
	completedAt, alreadyDone, err := CompletedAt(conn)
	if err != nil {
		return nil, err
	}

	if alreadyDone && !opts.Force {
		return &Report{AlreadyComplete: true, CompletedAt: completedAt}, nil
	}

	saved, err := loadProgress(conn)
	if err != nil {
		return nil, err
	}

	if opts.Force {
		saved = progress{}
	}

	run := newRunner(read, conn, processor, opts, &saved)
	run.report.Resumed = saved.LastProjectID > 0 || len(saved.InFlight) > 0

	err = run.walkProjects(ctx)
	if err != nil {
		return nil, errors.Join(err, run.flush())
	}

	finishedAt := time.Now().UTC()

	err = markCompleted(conn, finishedAt)
	if err != nil {
		return nil, err
	}

	run.report.CompletedAt = finishedAt

	return &run.report, nil
}

// afterCeiling reports whether an activity happened at or after
// Options.Until. A zero timestamp is below the ceiling.
func (r *runner) afterCeiling(occurredAt time.Time) bool {
	if r.opts.Until.IsZero() || occurredAt.IsZero() {
		return false
	}

	return !occurredAt.Before(r.opts.Until)
}

// process hands normalized activity to the processor, retrying a failed
// activity: concurrent walks can collide in the database on the same user,
// and the processor discards what an attempt already counted.
func (r *runner) process(ctx context.Context, activities []activity.Event) error {
	for i := range activities {
		err := r.processWithRetry(ctx, &activities[i])
		if err != nil {
			return err
		}
	}

	return nil
}

// processWithRetry hands one activity to the processor up to
// processAttempts times.
func (r *runner) processWithRetry(ctx context.Context, event *activity.Event) error {
	delay := processRetryDelay

	for attempt := 1; ; attempt++ {
		err := r.processor.Process(ctx, event)
		if err == nil {
			return nil
		}

		if attempt == processAttempts || ctx.Err() != nil {
			return fmt.Errorf("failed to process %s activity %q: %w", event.Kind, event.DedupKey, err)
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("failed to process %s activity %q: %w", event.Kind, event.DedupKey, err)
		case <-time.After(delay):
		}

		delay *= 2
	}
}
