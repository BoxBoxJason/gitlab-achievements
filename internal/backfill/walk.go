package backfill

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// walkEvents replays a project's events oldest first, resuming from
// the saved date cursor.
//
// Proof: BACK-3, BACK-4 in _proofs/Proofs/Sync/Backfill.lean.
func (w *projectWalk) walkEvents(ctx context.Context) error {
	opt := &gitlab.ListProjectVisibleEventsOptions{
		ListOptions: gitlab.ListOptions{
			Pagination: keysetPagination,
			PerPage:    pageSize,
			Sort:       "asc",
		},
	}

	floor := w.cursor.eventsFloor(w.owner.opts.Since)
	if !floor.IsZero() {
		// The after filter is exclusive and day-granular.
		after := gitlab.ISOTime(floor.UTC().AddDate(0, 0, -1))
		opt.After = &after
	}

	for event, err := range w.owner.read.ListProjectVisibleEvents(w.id, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list events for project %d: %w", w.id, err)
		}

		occurredAt := eventsapi.ParseEventTime(event.CreatedAt)
		if w.owner.afterCeiling(occurredAt) || w.owner.beforeSince(occurredAt) {
			continue
		}

		commits, commitsErr := eventsapi.IncludedAuthoredCommits(ctx, w.commits, w.owner.opts.Actors, event)
		if commitsErr != nil {
			return fmt.Errorf("project %d: %w", w.id, commitsErr)
		}

		activities := append(eventsapi.NormalizeProjectEvent(event), eventsapi.NormalizeWikiPageEvent(event, w.path)...)

		processErr := w.owner.process(ctx, append(activities, commits...))
		if processErr != nil {
			return processErr
		}

		w.advanceEventsCursor(event)

		countErr := w.counted(func(report *Report) { report.Events++ })
		if countErr != nil {
			return countErr
		}
	}

	return nil
}

// beforeSince reports whether a dated record predates BACKFILL_SINCE.
func (r *runner) beforeSince(occurredAt time.Time) bool {
	return !occurredAt.IsZero() && occurredAt.Before(r.opts.Since)
}

// advanceEventsCursor moves the project's date cursor forward to the
// event's date. It never moves backwards.
func (w *projectWalk) advanceEventsCursor(event *gitlab.ProjectEvent) {
	occurredAt := eventsapi.ParseEventTime(event.CreatedAt)
	if occurredAt.IsZero() {
		return
	}

	date := occurredAt.Format(cursorDateLayout)
	if date > w.cursor.EventsCursor {
		w.cursor.EventsCursor = date
	}
}

// walkPipelines replays a project's pipelines in ID order,
// resuming after the saved pipeline ID. The latest outcome per ref is
// tracked to detect build fixes.
func (w *projectWalk) walkPipelines(ctx context.Context) error {
	pipelines, err := w.listPipelines(ctx)
	if err != nil {
		return err
	}

	outcomes := map[string]gitlab.BuildStateValue{}

	for i := range pipelines {
		pipeline := pipelines[i].restPipeline(w.id)

		previous := outcomes[pipeline.Ref]
		recordOutcome(outcomes, pipeline)

		if pipeline.ID <= w.cursor.LastPipelineID || w.owner.afterCeiling(eventsapi.TimeOrZero(pipeline.CreatedAt)) {
			continue
		}

		if previous == "" {
			previous, err = w.outcomeBeforeSince(ctx, pipeline)
			if err != nil {
				return err
			}
		}

		err = w.owner.process(ctx, append(eventsapi.NormalizePipeline(pipeline), eventsapi.NormalizePipelineFix(pipeline, previous)...))
		if err != nil {
			return err
		}

		w.cursor.LastPipelineID = pipeline.ID

		err = w.counted(func(report *Report) { report.Pipelines++ })
		if err != nil {
			return err
		}
	}

	return nil
}

// outcomeBeforeSince asks how the ref's build stood before a passing pipeline
// whose predecessor BACKFILL_SINCE left out of the walk. It is empty for any
// other pipeline.
//
// Proof: PIPE-4 in _proofs/Proofs/Sync/PipelineHistory.lean.
func (w *projectWalk) outcomeBeforeSince(ctx context.Context, pipeline *gitlab.Pipeline) (gitlab.BuildStateValue, error) {
	if w.owner.opts.Since.IsZero() || pipeline.Ref == "" || gitlab.BuildStateValue(pipeline.Status) != gitlab.Success {
		return "", nil
	}

	outcomes, err := w.owner.read.LastPipelineOutcomes(w.id, pipeline.Ref, []int64{pipeline.ID}, gitlab.WithContext(ctx))
	if err != nil {
		return "", fmt.Errorf("failed to look up the pipeline before %d in project %d: %w", pipeline.ID, w.id, err)
	}

	return outcomes[pipeline.ID], nil
}

// listPipelines returns summaries of the project's pipelines created since
// the floor, oldest first.
func (w *projectWalk) listPipelines(ctx context.Context) ([]pipelineSummary, error) {
	filter := &gitlabclient.PipelineFilter{}

	// Created since the floor implies updated since it.
	since := w.owner.opts.Since
	if !since.IsZero() {
		filter.UpdatedAfter = &since
	}

	builder := &summaryBuilder{strings: map[string]string{}, users: map[int64]*gitlab.BasicUser{}}

	var pipelines []pipelineSummary

	for pipeline, err := range w.owner.read.ListProjectPipelinesWithUser(w.path, w.id, filter, gitlab.WithContext(ctx)) {
		if err != nil {
			return nil, fmt.Errorf("failed to list pipelines for project %d: %w", w.id, err)
		}

		if !since.IsZero() && eventsapi.TimeOrZero(pipeline.CreatedAt).Before(since) {
			continue
		}

		pipelines = append(pipelines, builder.summarize(pipeline))
	}

	slices.SortFunc(pipelines, func(a, b pipelineSummary) int { return cmp.Compare(a.id, b.id) })

	return pipelines, nil
}

// recordOutcome records a successful or failed pipeline as the latest
// outcome on its ref.
//
// Proof: PIPE-2 in _proofs/Proofs/Sync/PipelineHistory.lean.
func recordOutcome(outcomes map[string]gitlab.BuildStateValue, pipeline *gitlab.Pipeline) {
	status := gitlab.BuildStateValue(pipeline.Status)
	if status == gitlab.Success || status == gitlab.Failed {
		outcomes[pipeline.Ref] = status
	}
}

// walkMergeRequests replays a project's merged merge requests, to
// credit their authors. It keeps no cursor.
func (w *projectWalk) walkMergeRequests(ctx context.Context) error {
	opt := &gitlab.ListProjectMergeRequestsOptions{
		ListOptions: gitlab.ListOptions{PerPage: pageSize},
		State:       new("merged"),
		OrderBy:     new("created_at"),
		Sort:        new("asc"),
	}

	since := w.owner.opts.Since

	// Merged since the floor implies updated since it.
	if !since.IsZero() {
		opt.UpdatedAfter = &since
	}

	for merged, err := range w.owner.read.ListProjectMergeRequests(w.id, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list merge requests for project %d: %w", w.id, err)
		}

		mergedAt := eventsapi.TimeOrZero(merged.MergedAt)
		if w.owner.afterCeiling(mergedAt) || !since.IsZero() && mergedAt.Before(since) {
			continue
		}

		processErr := w.owner.process(ctx, eventsapi.NormalizeMergedMergeRequest(merged))
		if processErr != nil {
			return processErr
		}

		countErr := w.counted(func(report *Report) { report.MergeRequests++ })
		if countErr != nil {
			return countErr
		}
	}

	return nil
}

// walkReleases replays a project's releases in the window. It keeps
// no cursor.
func (w *projectWalk) walkReleases(ctx context.Context) error {
	opt := &gitlab.ListReleasesOptions{
		ListOptions: gitlab.ListOptions{PerPage: pageSize},
		OrderBy:     new("created_at"),
		Sort:        new("asc"),
	}

	since := w.owner.opts.Since

	for release, err := range w.owner.read.ListReleases(w.id, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list releases for project %d: %w", w.id, err)
		}

		createdAt := eventsapi.TimeOrZero(release.CreatedAt)
		if w.owner.afterCeiling(createdAt) || !since.IsZero() && createdAt.Before(since) {
			continue
		}

		processErr := w.owner.process(ctx, eventsapi.NormalizeRelease(w.id, release))
		if processErr != nil {
			return processErr
		}

		countErr := w.counted(func(report *Report) { report.Releases++ })
		if countErr != nil {
			return countErr
		}
	}

	return nil
}
