package webhook

import (
	"context"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// lookUp derives the activities a delivery implies but does not describe,
// by asking the API: resolved threads, release authors and build fixes.
func (r *Receiver) lookUp(ctx context.Context, parsed any, receivedAt time.Time) []activity.Event {
	switch payload := parsed.(type) {
	case *gitlab.MergeEvent:
		return r.resolvedDiscussions(ctx, payload, receivedAt)
	case *gitlab.ReleaseEvent:
		return r.publishedRelease(ctx, payload, receivedAt)
	case *gitlab.PipelineEvent:
		return r.fixedPipeline(ctx, payload, receivedAt)
	default:
		return nil
	}
}

// fixedPipeline reports a successful pipeline as having fixed the build
// when the previous pipeline on its ref failed. Lookup failures are logged.
func (r *Receiver) fixedPipeline(ctx context.Context, event *gitlab.PipelineEvent, receivedAt time.Time) []activity.Event {
	if r.pipelines == nil || !pipelinePassed(event) {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, apiFetchTimeout)
	defer cancel()

	attrs := event.ObjectAttributes

	previous, err := r.pipelines.LastPipelineOutcome(event.Project.ID, attrs.Ref, attrs.ID, gitlab.WithContext(ctx))
	if err != nil {
		zap.L().Warn("failed to look up the pipeline before a passing one",
			zap.Int64("project_id", event.Project.ID),
			zap.Int64("pipeline_id", attrs.ID),
			zap.Error(err),
		)

		return nil
	}

	return normalizePipelineFix(event, previous, receivedAt)
}

// publishedRelease reads the release a creation hook is about, to credit
// its author. Read failures are logged.
func (r *Receiver) publishedRelease(ctx context.Context, event *gitlab.ReleaseEvent, receivedAt time.Time) []activity.Event {
	if r.releases == nil || !releaseCreated(event) {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, apiFetchTimeout)
	defer cancel()

	release, err := r.releases.GetRelease(event.Project.ID, event.Tag, gitlab.WithContext(ctx))
	if err != nil {
		zap.L().Warn("failed to read a release to credit its author",
			zap.Int64("project_id", event.Project.ID),
			zap.String("tag", event.Tag),
			zap.Error(err),
		)

		return nil
	}

	return normalizeRelease(event, release, receivedAt)
}

// resolvedDiscussions reads the discussions of the merge request a hook is
// about and reports the resolved ones. Read failures are logged.
func (r *Receiver) resolvedDiscussions(ctx context.Context, event *gitlab.MergeEvent, receivedAt time.Time) []activity.Event {
	if r.discussions == nil || !resolutionCandidate(event) {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, apiFetchTimeout)
	defer cancel()

	projectID := event.ObjectAttributes.TargetProjectID
	if projectID == 0 {
		projectID = event.Project.ID
	}

	var discussions []*gitlab.Discussion

	opts := &gitlab.ListMergeRequestDiscussionsOptions{ListOptions: gitlab.ListOptions{PerPage: discussionsPerPage}}

	for discussion, err := range r.discussions.ListMergeRequestDiscussions(projectID, event.ObjectAttributes.IID, opts, gitlab.WithContext(ctx)) {
		if err != nil {
			zap.L().Warn("failed to read merge request discussions for a resolution check",
				zap.Int64("project_id", projectID),
				zap.Int64("merge_request_iid", event.ObjectAttributes.IID),
				zap.Error(err),
			)

			break
		}

		discussions = append(discussions, discussion)
	}

	return normalizeDiscussions(discussions, projectID, receivedAt)
}
