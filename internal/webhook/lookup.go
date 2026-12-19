package webhook

import (
	"context"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
)

// lookUp derives the activities a delivery implies but does not describe,
// by asking the API: authored commits, resolved threads, release authors,
// closed milestones and build fixes.
func (r *Receiver) lookUp(ctx context.Context, parsed any, receivedAt time.Time) []activity.Event {
	switch payload := parsed.(type) {
	case *gitlab.PushEvent:
		return r.authoredCommits(ctx, payload, receivedAt)
	case *gitlab.MergeEvent:
		return r.resolvedDiscussions(ctx, payload, receivedAt)
	case *gitlab.ReleaseEvent:
		return r.publishedRelease(ctx, payload, receivedAt)
	case *gitlab.MilestoneWebhookEvent:
		return r.closedMilestone(ctx, payload)
	case *gitlab.PipelineEvent:
		return r.fixedPipeline(ctx, payload, receivedAt)
	default:
		return nil
	}
}

// authoredCommits credits a branch push's pusher with the commits they
// authored. Lookup failures are logged and leave the commits to the
// reconciliation sync.
func (r *Receiver) authoredCommits(ctx context.Context, event *gitlab.PushEvent, receivedAt time.Time) []activity.Event {
	if r.authors == nil || event == nil || event.UserID == 0 || event.TotalCommitsCount <= 0 {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, apiFetchTimeout)
	defer cancel()

	emails := make([]string, 0, len(event.Commits))
	for _, commit := range event.Commits {
		if commit != nil {
			emails = append(emails, commit.Author.Email)
		}
	}

	authored, err := r.authors.Authored(ctx, &eventsapi.Push{
		ProjectID:    event.ProjectID,
		PusherID:     event.UserID,
		Before:       event.Before,
		After:        event.After,
		Total:        event.TotalCommitsCount,
		AuthorEmails: emails,
	})
	if err != nil {
		zap.L().Warn("failed to count the commits a pusher authored",
			zap.Int64("project_id", event.ProjectID),
			zap.String("ref", event.Ref),
			zap.Int64("user_id", event.UserID),
			zap.Error(err),
		)

		return nil
	}

	if authored == 0 {
		return nil
	}

	base := pushBase(event, receivedAt)

	return []activity.Event{activityFrom(&base, activity.KindCommit, authored)}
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
