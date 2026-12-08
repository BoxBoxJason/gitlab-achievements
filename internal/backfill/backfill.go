// Package backfill walks a GitLab instance's history once, so earlier
// activity earns achievements.
//
// Projects are visited in ascending ID order, and each one's history is read
// from the Events, Pipelines, merge requests and releases APIs, normalized by
// the eventsapi package and handed to an activity.Processor. Progress is
// persisted as the walk goes (see progress.go), so an interrupted run
// resumes, and a completed run is not repeated.
package backfill

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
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
)

// historyReader is the subset of gitlabclient.ReadClient the walk needs.
type historyReader interface {
	ListProjects(opt *gitlab.ListProjectsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Project, error]
	ListProjectVisibleEvents(pid any, opt *gitlab.ListProjectVisibleEventsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.ProjectEvent, error]
	ListProjectPipelines(pid any, opt *gitlab.ListProjectPipelinesOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.PipelineInfo, error]
	GetPipeline(pid any, pipeline int64, options ...gitlab.RequestOptionFunc) (*gitlab.Pipeline, error)
	ListProjectMergeRequests(pid any, opt *gitlab.ListProjectMergeRequestsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.BasicMergeRequest, error]
	ListReleases(pid any, opt *gitlab.ListReleasesOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Release, error]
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

	run := &runner{
		read:      read,
		conn:      conn,
		processor: processor,
		opts:      *opts,
		progress:  saved,
	}
	run.report.Resumed = saved.LastProjectID > 0 || saved.CurrentProjectID > 0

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

// runner carries the state one Run threads through the walk.
type runner struct {
	read      historyReader
	conn      *gorm.DB
	processor activity.Processor
	// projectPath is the path of the project being walked, which wiki page
	// keys use.
	projectPath string
	opts        Options
	progress    progress
	report      Report
	// sinceFlush counts records processed since the cursor was persisted.
	sinceFlush int
}

// walkProjects visits every group-owned project in ascending ID order,
// resuming after the last project a previous run finished.
func (r *runner) walkProjects(ctx context.Context) error {
	opt := &gitlab.ListProjectsOptions{
		ListOptions: gitlab.ListOptions{
			Pagination: keysetPagination,
			PerPage:    pageSize,
			OrderBy:    "id",
			Sort:       "asc",
		},
		Simple: new(true),
	}

	// Copied so the filter keeps its starting value as the cursor
	// advances.
	if resumeAfter := r.progress.LastProjectID; resumeAfter > 0 {
		opt.IDAfter = &resumeAfter
	}

	for project, err := range r.read.ListProjects(opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list projects: %w", err)
		}

		if !gitlabclient.ProjectOwnedByGroup(project) {
			r.report.ProjectsSkipped++

			continue
		}

		r.projectPath = project.PathWithNamespace

		err = r.walkProject(ctx, project.ID)
		if err != nil {
			return err
		}
	}

	return nil
}

// projectPhase is one of the pulls a project's history is read in.
type projectPhase struct {
	walk func(ctx context.Context, projectID int64) error
	name phase
}

// projectPhases lists the pulls in the order they run. New phases go at
// the end, to keep saved cursors valid.
func (r *runner) projectPhases() []projectPhase {
	return []projectPhase{
		{name: phaseEvents, walk: r.walkProjectEvents},
		{name: phasePipelines, walk: r.walkProjectPipelines},
		{name: phaseMergeRequests, walk: r.walkProjectMergeRequests},
		{name: phaseReleases, walk: r.walkProjectReleases},
	}
}

// walkProject reads one project's history phase by phase, resuming at the
// saved phase. Projects that cannot be read are skipped.
func (r *runner) walkProject(ctx context.Context, projectID int64) error {
	r.progress.startProject(projectID)

	phases := r.projectPhases()

	start := max(slices.IndexFunc(phases, func(p projectPhase) bool { return p.name == r.progress.Phase }), 0)

	for _, current := range phases[start:] {
		r.progress.Phase = current.name

		err := current.walk(ctx, projectID)
		if err != nil {
			return r.handleProjectError(projectID, string(current.name), err)
		}
	}

	r.progress.finishProject(projectID)
	r.report.Projects++

	return r.flush()
}

// handleProjectError skips the project on a not-found or permission error,
// and returns any other error.
func (r *runner) handleProjectError(projectID int64, phaseName string, err error) error {
	if !gitlabclient.IsNotFound(err) && !gitlabclient.IsPermissionError(err) {
		return err
	}

	zap.L().Warn("skipping project this app cannot read",
		zap.Int64("project_id", projectID),
		zap.String("phase", phaseName),
		zap.Error(err),
	)

	r.progress.finishProject(projectID)
	r.report.ProjectsSkipped++

	return r.flush()
}

// afterCeiling reports whether an activity happened at or after
// Options.Until. A zero timestamp is below the ceiling.
func (r *runner) afterCeiling(occurredAt time.Time) bool {
	if r.opts.Until.IsZero() || occurredAt.IsZero() {
		return false
	}

	return !occurredAt.Before(r.opts.Until)
}

// process hands normalized activity to the processor.
func (r *runner) process(ctx context.Context, activities []activity.Event) error {
	for i := range activities {
		event := &activities[i]

		err := r.processor.Process(ctx, event)
		if err != nil {
			return fmt.Errorf("failed to process %s activity %q: %w", event.Kind, event.DedupKey, err)
		}
	}

	return nil
}

// maybeFlush persists the cursor once enough records have gone by since the
// last write.
func (r *runner) maybeFlush() error {
	r.sinceFlush++

	if r.sinceFlush < progressFlushRecords {
		return nil
	}

	return r.flush()
}

// flush persists the cursor a resumed run picks up from.
func (r *runner) flush() error {
	r.sinceFlush = 0

	return saveProgress(r.conn, r.progress)
}
