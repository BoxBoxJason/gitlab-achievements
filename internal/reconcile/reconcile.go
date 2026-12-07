// Package reconcile re-reads a recent window of instance activity through
// GitLab's REST APIs and feeds it to the achievement engine, recovering
// activity from lost webhook deliveries.
//
// Activity is normalized by the eventsapi package, whose dedup keys match the
// webhook path's, so activity already counted is discarded by the engine.
// Jobs, deployments, emoji reactions, resolved discussions and fast merges
// are not reported by these APIs and are not recovered.
//
// A pass reads only projects with activity in the window
// (last_activity_after).
package reconcile

import (
	"context"
	"fmt"
	"iter"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

const (
	// pageSize is how many records each API page carries; GitLab caps
	// per_page at 100.
	pageSize = 100
	// keysetPagination requests keyset pagination where supported.
	keysetPagination = "keyset"
)

// activityReader is the subset of gitlabclient.ReadClient a pass needs.
type activityReader interface {
	ListProjects(opt *gitlab.ListProjectsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Project, error]
	ListProjectVisibleEvents(pid any, opt *gitlab.ListProjectVisibleEventsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.ProjectEvent, error]
	ListProjectPipelines(pid any, opt *gitlab.ListProjectPipelinesOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.PipelineInfo, error]
	GetPipeline(pid any, pipeline int64, options ...gitlab.RequestOptionFunc) (*gitlab.Pipeline, error)
	ListProjectMergeRequests(pid any, opt *gitlab.ListProjectMergeRequestsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.BasicMergeRequest, error]
	ListReleases(pid any, opt *gitlab.ListReleasesOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Release, error]
	LastPipelineOutcome(pid any, ref string, beforeID int64, options ...gitlab.RequestOptionFunc) (gitlab.BuildStateValue, error)
}

// Options tunes a reconciliation pass.
type Options struct {
	// Commits credits pushers with the commits they authored. Nil credits
	// no commits.
	Commits eventsapi.CommitAuthorship
	// Actors skips commit lookups for pushers it excludes. Nil looks up
	// every pusher.
	Actors ActorFilter
	// Now overrides the clock, for tests. The zero value uses time.Now.
	Now func() time.Time
	// Lookback is the minimum window a pass covers, counted back from the
	// moment it starts. It should exceed the interval between passes.
	Lookback time.Duration
}

// ActorFilter decides whether a user's activity is left out, satisfied by
// *engine.Engine.
type ActorFilter interface {
	Excludes(ctx context.Context, gitlabUserID int64, username string) (bool, error)
}

// Report summarizes what a pass did.
type Report struct {
	// Since and Until bound the window the pass actually covered.
	Since time.Time
	Until time.Time
	// Projects counts projects whose recent activity was re-read.
	Projects int
	// ProjectsSkipped counts projects that are not group-owned, cannot be
	// read, or vanished mid-pass.
	ProjectsSkipped int
	// Events counts Events API records re-read.
	Events int
	// Pipelines counts pipelines re-read.
	Pipelines int
	// MergeRequests counts merged merge requests re-read.
	MergeRequests int
	// Releases counts releases re-read.
	Releases int
	// Gap is how long it had been since the last successful pass, beyond the
	// lookback.
	Gap time.Duration
}

// Run re-reads the recent activity window and feeds it to processor.
//
// The window starts at the earlier of Options.Lookback before now and the
// last successful pass. The watermark only advances when the pass succeeds.
func Run(ctx context.Context, read activityReader, conn *gorm.DB, processor activity.Processor, opts Options) (*Report, error) {
	startedAt := opts.now()

	since, gap, err := window(conn, startedAt, opts.Lookback)
	if err != nil {
		return nil, err
	}

	run := &runner{
		read:      read,
		processor: processor,
		commits:   opts.Commits,
		actors:    opts.Actors,
		since:     since,
		report:    Report{Since: since, Until: startedAt, Gap: gap},
	}

	err = run.walkProjects(ctx)
	if err != nil {
		return nil, err
	}

	err = markCompleted(conn, startedAt)
	if err != nil {
		return nil, err
	}

	return &run.report, nil
}

// runner carries the state one Run threads through the pass.
type runner struct {
	read      activityReader
	processor activity.Processor
	commits   eventsapi.CommitAuthorship
	actors    ActorFilter
	// projectPath is the path of the project being walked, which wiki page
	// keys use.
	projectPath string
	since       time.Time
	report      Report
}

// walkProjects visits every group-owned project with activity since the
// window opened.
func (r *runner) walkProjects(ctx context.Context) error {
	opt := &gitlab.ListProjectsOptions{
		ListOptions: gitlab.ListOptions{
			Pagination: keysetPagination,
			PerPage:    pageSize,
			OrderBy:    "id",
			Sort:       "asc",
		},
		LastActivityAfter: &r.since,
		Simple:            new(true),
	}

	for project, err := range r.read.ListProjects(opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list recently active projects: %w", err)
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

// walkProject re-reads one project's recent events, pipelines, merges and
// releases. Projects that cannot be read are skipped.
func (r *runner) walkProject(ctx context.Context, projectID int64) error {
	err := r.walkProjectEvents(ctx, projectID)
	if err != nil {
		return r.handleProjectError(projectID, "events", err)
	}

	err = r.walkProjectPipelines(ctx, projectID)
	if err != nil {
		return r.handleProjectError(projectID, "pipelines", err)
	}

	err = r.walkProjectMergeRequests(ctx, projectID)
	if err != nil {
		return r.handleProjectError(projectID, "merge_requests", err)
	}

	err = r.walkProjectReleases(ctx, projectID)
	if err != nil {
		return r.handleProjectError(projectID, "releases", err)
	}

	r.report.Projects++

	return nil
}

// handleProjectError skips the project on a not-found or permission error,
// and returns any other error.
func (r *runner) handleProjectError(projectID int64, phase string, err error) error {
	if !gitlabclient.IsNotFound(err) && !gitlabclient.IsPermissionError(err) {
		return err
	}

	zap.L().Warn("skipping project this app cannot read",
		zap.Int64("project_id", projectID),
		zap.String("phase", phase),
		zap.Error(err),
	)

	r.report.ProjectsSkipped++

	return nil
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

// now reads the clock the options select.
func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}

	return time.Now()
}
