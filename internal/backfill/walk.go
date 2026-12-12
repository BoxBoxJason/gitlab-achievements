package backfill

import (
	"cmp"
	"context"
	"fmt"
	"slices"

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

	counter := eventsapi.ForProject(r.opts.Commits, projectID, r.opts.Since)

	for event, err := range r.read.ListProjectVisibleEvents(projectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list events for project %d: %w", projectID, err)
		}

		if r.afterCeiling(eventsapi.ParseEventTime(event.CreatedAt)) {
			continue
		}

		commits, commitsErr := eventsapi.IncludedAuthoredCommits(ctx, counter, r.opts.Actors, event)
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
	pipelines, err := r.listPipelines(ctx, projectID)
	if err != nil {
		return err
	}

	outcomes := map[string]gitlab.BuildStateValue{}

	for i := range pipelines {
		pipeline := pipelines[i].restPipeline(projectID)

		previous := outcomes[pipeline.Ref]
		recordOutcome(outcomes, pipeline)

		if pipeline.ID <= r.progress.LastPipelineID || r.afterCeiling(eventsapi.TimeOrZero(pipeline.CreatedAt)) {
			continue
		}

		err = r.process(ctx, append(eventsapi.NormalizePipeline(pipeline), eventsapi.NormalizePipelineFix(pipeline, previous)...))
		if err != nil {
			return err
		}

		r.report.Pipelines++
		r.progress.LastPipelineID = pipeline.ID

		err = r.maybeFlush()
		if err != nil {
			return err
		}
	}

	return nil
}

// listPipelines returns summaries of the project's pipelines created since
// the floor, oldest first.
func (r *runner) listPipelines(ctx context.Context, projectID int64) ([]pipelineSummary, error) {
	filter := &gitlabclient.PipelineFilter{}

	// Created since the floor implies updated since it.
	if !r.opts.Since.IsZero() {
		filter.UpdatedAfter = &r.opts.Since
	}

	builder := &summaryBuilder{strings: map[string]string{}, users: map[int64]*gitlab.BasicUser{}}

	var pipelines []pipelineSummary

	for pipeline, err := range r.read.ListProjectPipelinesWithUser(r.projectPath, projectID, filter, gitlab.WithContext(ctx)) {
		if err != nil {
			return nil, fmt.Errorf("failed to list pipelines for project %d: %w", projectID, err)
		}

		if !r.opts.Since.IsZero() && eventsapi.TimeOrZero(pipeline.CreatedAt).Before(r.opts.Since) {
			continue
		}

		pipelines = append(pipelines, builder.summarize(pipeline))
	}

	slices.SortFunc(pipelines, func(a, b pipelineSummary) int { return cmp.Compare(a.id, b.id) })

	return pipelines, nil
}

// recordOutcome records a successful or failed pipeline as the latest
// outcome on its ref.
func recordOutcome(outcomes map[string]gitlab.BuildStateValue, pipeline *gitlab.Pipeline) {
	status := gitlab.BuildStateValue(pipeline.Status)
	if status == gitlab.Success || status == gitlab.Failed {
		outcomes[pipeline.Ref] = status
	}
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
