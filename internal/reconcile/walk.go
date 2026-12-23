package reconcile

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// phases lists what a project's activity is read in, in the order it is read.
//
//nolint:gochecknoglobals // a package-level lookup table, read-only after init
var phases = []string{phaseEvents, phasePipelines, phaseMergeRequests, phaseReleases}

// The names of the phases, which unread records are keyed on.
const (
	phaseEvents        = "events"
	phasePipelines     = "pipelines"
	phaseMergeRequests = "merge_requests"
	phaseReleases      = "releases"
)

// walkPhase re-reads one phase of a project's activity since the given time.
func (r *runner) walkPhase(ctx context.Context, key unreadKey, since time.Time) error {
	counted := &r.report.Events
	walk := &eventsapi.Walk{
		Read:        r.read,
		Commits:     r.commits,
		Actors:      r.actors,
		Path:        r.projectPath,
		ProjectID:   key.projectID,
		Since:       since,
		EventsFrom:  since,
		NewestFirst: true,
	}
	walk.Handle = func(ctx context.Context, _ time.Time, activities []activity.Event) error {
		err := r.process(ctx, activities)
		if err == nil {
			*counted++
		}

		return err
	}

	read := walk.Events

	switch key.phase {
	case phasePipelines:
		return r.walkProjectPipelines(ctx, key.projectID, since)
	case phaseMergeRequests:
		read, counted = walk.MergeRequests, &r.report.MergeRequests
	case phaseReleases:
		read, counted = walk.Releases, &r.report.Releases
	default:
	}

	return read(ctx)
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
