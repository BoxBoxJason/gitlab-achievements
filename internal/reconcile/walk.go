package reconcile

import (
	"context"
	"fmt"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// walkProjectEvents re-reads a project's events over the window. The
// day-granular after filter is set a day early, and events before the
// window are skipped.
func (r *runner) walkProjectEvents(ctx context.Context, projectID int64) error {
	after := gitlab.ISOTime(r.since.AddDate(0, 0, -1))

	opt := &gitlab.ListProjectVisibleEventsOptions{
		ListOptions: gitlab.ListOptions{
			Pagination: keysetPagination,
			PerPage:    pageSize,
			Sort:       "asc",
		},
		After: &after,
	}

	for event, err := range r.read.ListProjectVisibleEvents(projectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list events for project %d: %w", projectID, err)
		}

		if eventsapi.ParseEventTime(event.CreatedAt).Before(r.since) {
			continue
		}

		commits, commitsErr := r.authoredCommits(ctx, event)
		if commitsErr != nil {
			return fmt.Errorf("project %d: %w", projectID, commitsErr)
		}

		activities := append(eventsapi.NormalizeProjectEvent(event), eventsapi.NormalizeWikiPageEvent(event, r.projectPath)...)

		processErr := r.process(ctx, append(activities, commits...))
		if processErr != nil {
			return processErr
		}

		r.report.Events++
	}

	return nil
}

// authoredCommits credits a push's author with the commits they authored,
// unless the actor filter excludes them.
func (r *runner) authoredCommits(ctx context.Context, event *gitlab.ProjectEvent) ([]activity.Event, error) {
	if r.commits == nil || !eventsapi.CreditsCommits(event) {
		return nil, nil
	}

	if r.actors != nil {
		excluded, err := r.actors.Excludes(ctx, event.AuthorID, eventsapi.EventAuthorUsername(event))
		if err != nil {
			return nil, fmt.Errorf("failed to check whether pusher %d is excluded: %w", event.AuthorID, err)
		}

		if excluded {
			return nil, nil
		}
	}

	commits, err := eventsapi.AuthoredCommits(ctx, r.commits, event)
	if err != nil {
		return nil, fmt.Errorf("failed to credit the commits of event %d: %w", event.ID, err)
	}

	return commits, nil
}

// walkProjectPipelines re-reads a project's pipelines updated in the
// window.
func (r *runner) walkProjectPipelines(ctx context.Context, projectID int64) error {
	opt := &gitlab.ListProjectPipelinesOptions{
		ListOptions:  gitlab.ListOptions{PerPage: pageSize},
		UpdatedAfter: &r.since,
		OrderBy:      new("id"),
		Sort:         new("asc"),
	}

	for info, err := range r.read.ListProjectPipelines(projectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list pipelines for project %d: %w", projectID, err)
		}

		processErr := r.processPipeline(ctx, projectID, info.ID)
		if processErr != nil {
			return processErr
		}
	}

	return nil
}

// walkProjectMergeRequests re-reads the merge requests merged in the
// window, to credit their authors.
func (r *runner) walkProjectMergeRequests(ctx context.Context, projectID int64) error {
	opt := &gitlab.ListProjectMergeRequestsOptions{
		ListOptions:  gitlab.ListOptions{PerPage: pageSize},
		State:        new("merged"),
		UpdatedAfter: &r.since,
	}

	for merged, err := range r.read.ListProjectMergeRequests(projectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list merge requests for project %d: %w", projectID, err)
		}

		if merged.MergedAt == nil || merged.MergedAt.Before(r.since) {
			continue
		}

		processErr := r.process(ctx, eventsapi.NormalizeMergedMergeRequest(merged))
		if processErr != nil {
			return processErr
		}

		r.report.MergeRequests++
	}

	return nil
}

// walkProjectReleases re-reads the releases created in the window, listing
// them newest first until one predates the window.
func (r *runner) walkProjectReleases(ctx context.Context, projectID int64) error {
	opt := &gitlab.ListReleasesOptions{
		ListOptions: gitlab.ListOptions{PerPage: pageSize},
		OrderBy:     new("created_at"),
		Sort:        new("desc"),
	}

	for release, err := range r.read.ListReleases(projectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list releases for project %d: %w", projectID, err)
		}

		if release.CreatedAt != nil && release.CreatedAt.Before(r.since) {
			break
		}

		processErr := r.process(ctx, eventsapi.NormalizeRelease(projectID, release))
		if processErr != nil {
			return processErr
		}

		r.report.Releases++
	}

	return nil
}

// processPipeline fetches one pipeline and processes its activities,
// including whether it fixed the build. A pipeline deleted since it was
// listed is skipped.
func (r *runner) processPipeline(ctx context.Context, projectID, pipelineID int64) error {
	pipeline, err := r.read.GetPipeline(projectID, pipelineID, gitlab.WithContext(ctx))
	if err != nil {
		if gitlabclient.IsNotFound(err) {
			return nil
		}

		return fmt.Errorf("failed to get pipeline %d of project %d: %w", pipelineID, projectID, err)
	}

	err = r.process(ctx, eventsapi.NormalizePipeline(pipeline))
	if err != nil {
		return err
	}

	err = r.processPipelineFix(ctx, projectID, pipeline)
	if err != nil {
		return err
	}

	r.report.Pipelines++

	return nil
}

// processPipelineFix counts a successful pipeline as having fixed the
// build when the previous pipeline on its ref failed.
func (r *runner) processPipelineFix(ctx context.Context, projectID int64, pipeline *gitlab.Pipeline) error {
	if gitlab.BuildStateValue(pipeline.Status) != gitlab.Success || pipeline.Ref == "" {
		return nil
	}

	previous, err := r.read.LastPipelineOutcome(projectID, pipeline.Ref, pipeline.ID, gitlab.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("failed to look up the pipeline before %d of project %d: %w", pipeline.ID, projectID, err)
	}

	return r.process(ctx, eventsapi.NormalizePipelineFix(pipeline, previous))
}
