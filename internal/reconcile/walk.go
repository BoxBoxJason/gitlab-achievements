package reconcile

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// walkProjectEvents re-reads a project's events over the window. The
// day-granular after filter is set a day early, and dated events before
// the window are skipped.
//
// Proof: REC-5, REC-6 in _proofs/Proofs/Sync/Reconcile.lean.
func (r *runner) walkProjectEvents(ctx context.Context, projectID int64, since time.Time) error {
	after := gitlab.ISOTime(since.UTC().AddDate(0, 0, -1))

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

		occurredAt := eventsapi.ParseEventTime(event.CreatedAt)
		if !occurredAt.IsZero() && occurredAt.Before(since) {
			continue
		}

		commits, commitsErr := eventsapi.IncludedAuthoredCommits(ctx, r.commits, r.actors, event)
		if commitsErr != nil {
			return fmt.Errorf("project %d: failed to credit the commits of event %d: %w", projectID, event.ID, commitsErr)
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

// walkProjectPipelines re-reads a project's pipelines updated in the
// window in ID order, then whether each passing one fixed its ref's build.
func (r *runner) walkProjectPipelines(ctx context.Context, projectID int64, since time.Time) error {
	filter := &gitlabclient.PipelineFilter{UpdatedAfter: &since}

	var pipelines []*gitlab.Pipeline

	for pipeline, err := range r.read.ListProjectPipelinesWithUser(r.projectPath, projectID, filter, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list pipelines for project %d: %w", projectID, err)
		}

		pipelines = append(pipelines, pipeline)
	}

	slices.SortFunc(pipelines, func(a, b *gitlab.Pipeline) int { return cmp.Compare(a.ID, b.ID) })

	var passed []*gitlab.Pipeline

	for _, pipeline := range pipelines {
		err := r.process(ctx, eventsapi.NormalizePipeline(pipeline))
		if err != nil {
			return err
		}

		r.report.Pipelines++

		if gitlab.BuildStateValue(pipeline.Status) == gitlab.Success && pipeline.Ref != "" {
			passed = append(passed, pipeline)
		}
	}

	return r.processPipelineFixes(ctx, projectID, passed)
}

// walkProjectMergeRequests re-reads the merge requests merged in the
// window, to credit their authors.
func (r *runner) walkProjectMergeRequests(ctx context.Context, projectID int64, since time.Time) error {
	opt := &gitlab.ListProjectMergeRequestsOptions{
		ListOptions:  gitlab.ListOptions{PerPage: pageSize},
		State:        new("merged"),
		UpdatedAfter: &since,
	}

	for merged, err := range r.read.ListProjectMergeRequests(projectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list merge requests for project %d: %w", projectID, err)
		}

		if merged.MergedAt == nil || merged.MergedAt.Before(since) {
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
func (r *runner) walkProjectReleases(ctx context.Context, projectID int64, since time.Time) error {
	opt := &gitlab.ListReleasesOptions{
		ListOptions: gitlab.ListOptions{PerPage: pageSize},
		OrderBy:     new("created_at"),
		Sort:        new("desc"),
	}

	for release, err := range r.read.ListReleases(projectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list releases for project %d: %w", projectID, err)
		}

		if release.CreatedAt != nil && release.CreatedAt.Before(since) {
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

// processPipelineFixes counts each passing pipeline, in the order given,
// as having fixed the build when the previous finished pipeline on its ref
// failed, with one lookup per ref.
func (r *runner) processPipelineFixes(ctx context.Context, projectID int64, passed []*gitlab.Pipeline) error {
	idsByRef := map[string][]int64{}
	for _, pipeline := range passed {
		idsByRef[pipeline.Ref] = append(idsByRef[pipeline.Ref], pipeline.ID)
	}

	outcomes := make(map[int64]gitlab.BuildStateValue, len(passed))

	for _, ref := range slices.Sorted(maps.Keys(idsByRef)) {
		refOutcomes, err := r.read.LastPipelineOutcomes(projectID, ref, idsByRef[ref], gitlab.WithContext(ctx))
		if err != nil {
			return fmt.Errorf("failed to look up the pipelines before those passing on %s in project %d: %w", ref, projectID, err)
		}

		maps.Copy(outcomes, refOutcomes)
	}

	for _, pipeline := range passed {
		err := r.process(ctx, eventsapi.NormalizePipelineFix(pipeline, outcomes[pipeline.ID]))
		if err != nil {
			return err
		}
	}

	return nil
}
