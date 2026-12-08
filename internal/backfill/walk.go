package backfill

import (
	"context"
	"fmt"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// walkProjectEvents replays a project's events oldest first, resuming from
// the saved date cursor.
func (r *runner) walkProjectEvents(ctx context.Context, projectID int64) error {
	opt := &gitlab.ListProjectVisibleEventsOptions{
		ListOptions: gitlab.ListOptions{
			Pagination: keysetPagination,
			PerPage:    pageSize,
			Sort:       "asc",
		},
	}

	floor := r.progress.eventsFloor(r.opts.Since)
	if !floor.IsZero() {
		// The after filter is exclusive and day-granular.
		after := gitlab.ISOTime(floor.AddDate(0, 0, -1))
		opt.After = &after
	}

	for event, err := range r.read.ListProjectVisibleEvents(projectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list events for project %d: %w", projectID, err)
		}

		if r.afterCeiling(eventsapi.ParseEventTime(event.CreatedAt)) {
			continue
		}

		commits, commitsErr := eventsapi.IncludedAuthoredCommits(ctx, r.opts.Commits, r.opts.Actors, event)
		if commitsErr != nil {
			return fmt.Errorf("project %d: %w", projectID, commitsErr)
		}

		activities := append(eventsapi.NormalizeProjectEvent(event), eventsapi.NormalizeWikiPageEvent(event, r.projectPath)...)

		processErr := r.process(ctx, append(activities, commits...))
		if processErr != nil {
			return processErr
		}

		r.report.Events++
		r.advanceEventsCursor(event)

		flushErr := r.maybeFlush()
		if flushErr != nil {
			return flushErr
		}
	}

	return nil
}

// advanceEventsCursor moves the project's date cursor forward to the
// event's date. It never moves backwards.
func (r *runner) advanceEventsCursor(event *gitlab.ProjectEvent) {
	occurredAt := eventsapi.ParseEventTime(event.CreatedAt)
	if occurredAt.IsZero() {
		return
	}

	date := occurredAt.Format(cursorDateLayout)
	if date > r.progress.EventsCursor {
		r.progress.EventsCursor = date
	}
}

// walkProjectPipelines replays a project's pipelines in ID order,
// resuming after the saved pipeline ID. The latest outcome per ref is
// tracked to detect build fixes; a ref's first pipeline in the window is
// never a fix.
func (r *runner) walkProjectPipelines(ctx context.Context, projectID int64) error {
	opt := &gitlab.ListProjectPipelinesOptions{
		ListOptions: gitlab.ListOptions{PerPage: pageSize},
		OrderBy:     new("id"),
		Sort:        new("asc"),
	}

	if !r.opts.Since.IsZero() {
		opt.CreatedAfter = &r.opts.Since
	}

	outcomes := map[string]gitlab.BuildStateValue{}

	for info, err := range r.read.ListProjectPipelines(projectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list pipelines for project %d: %w", projectID, err)
		}

		previous := outcomes[info.Ref]
		recordOutcome(outcomes, info)

		if info.ID <= r.progress.LastPipelineID {
			continue
		}

		// Checked before fetching the pipeline's detail.
		if r.afterCeiling(eventsapi.TimeOrZero(info.CreatedAt)) {
			continue
		}

		processErr := r.processPipeline(ctx, projectID, info.ID, previous)
		if processErr != nil {
			return processErr
		}

		r.progress.LastPipelineID = info.ID

		flushErr := r.maybeFlush()
		if flushErr != nil {
			return flushErr
		}
	}

	return nil
}

// recordOutcome records a successful or failed pipeline as the latest
// outcome on its ref.
func recordOutcome(outcomes map[string]gitlab.BuildStateValue, info *gitlab.PipelineInfo) {
	status := gitlab.BuildStateValue(info.Status)
	if status == gitlab.Success || status == gitlab.Failed {
		outcomes[info.Ref] = status
	}
}

// processPipeline fetches one pipeline and processes its activities, as a
// fix when previous is a failure. A pipeline deleted since it was listed is
// skipped.
func (r *runner) processPipeline(ctx context.Context, projectID, pipelineID int64, previous gitlab.BuildStateValue) error {
	pipeline, err := r.read.GetPipeline(projectID, pipelineID, gitlab.WithContext(ctx))
	if err != nil {
		if gitlabclient.IsNotFound(err) {
			return nil
		}

		return fmt.Errorf("failed to get pipeline %d of project %d: %w", pipelineID, projectID, err)
	}

	err = r.process(ctx, append(eventsapi.NormalizePipeline(pipeline), eventsapi.NormalizePipelineFix(pipeline, previous)...))
	if err != nil {
		return err
	}

	r.report.Pipelines++

	return nil
}

// walkProjectMergeRequests replays a project's merged merge requests, to
// credit their authors. It keeps no cursor.
func (r *runner) walkProjectMergeRequests(ctx context.Context, projectID int64) error {
	opt := &gitlab.ListProjectMergeRequestsOptions{
		ListOptions: gitlab.ListOptions{PerPage: pageSize},
		State:       new("merged"),
		OrderBy:     new("created_at"),
		Sort:        new("asc"),
	}

	// Merged since the floor implies updated since it.
	if !r.opts.Since.IsZero() {
		opt.UpdatedAfter = &r.opts.Since
	}

	for merged, err := range r.read.ListProjectMergeRequests(projectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list merge requests for project %d: %w", projectID, err)
		}

		mergedAt := eventsapi.TimeOrZero(merged.MergedAt)
		if r.afterCeiling(mergedAt) || !r.opts.Since.IsZero() && mergedAt.Before(r.opts.Since) {
			continue
		}

		processErr := r.process(ctx, eventsapi.NormalizeMergedMergeRequest(merged))
		if processErr != nil {
			return processErr
		}

		r.report.MergeRequests++

		flushErr := r.maybeFlush()
		if flushErr != nil {
			return flushErr
		}
	}

	return nil
}

// walkProjectReleases replays a project's releases in the window. It keeps
// no cursor.
func (r *runner) walkProjectReleases(ctx context.Context, projectID int64) error {
	opt := &gitlab.ListReleasesOptions{
		ListOptions: gitlab.ListOptions{PerPage: pageSize},
		OrderBy:     new("created_at"),
		Sort:        new("asc"),
	}

	for release, err := range r.read.ListReleases(projectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list releases for project %d: %w", projectID, err)
		}

		createdAt := eventsapi.TimeOrZero(release.CreatedAt)
		if r.afterCeiling(createdAt) || !r.opts.Since.IsZero() && createdAt.Before(r.opts.Since) {
			continue
		}

		processErr := r.process(ctx, eventsapi.NormalizeRelease(projectID, release))
		if processErr != nil {
			return processErr
		}

		r.report.Releases++

		flushErr := r.maybeFlush()
		if flushErr != nil {
			return flushErr
		}
	}

	return nil
}
