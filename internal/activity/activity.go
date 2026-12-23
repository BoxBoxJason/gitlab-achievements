// Package activity defines the normalized activity model that achievements
// are evaluated from.
//
// Producers (backfill, reconciliation, webhook ingestion) translate GitLab
// payloads into Event values, and a Processor (the achievement engine)
// consumes them.
package activity

import (
	"context"
	"time"
)

// Kind identifies what a user did.
type Kind string

const (
	// KindCommit is one or more commits pushed to a project. Event.Count
	// carries the number of commits.
	KindCommit Kind = "commit"
	// KindPush is a push, counted once regardless of how many commits it
	// carried or whether it added, updated or deleted a ref.
	KindPush Kind = "push"
	// KindBranchCreated is a branch created by a push.
	KindBranchCreated Kind = "branch_created"
	// KindTagCreated is a tag created by a push.
	KindTagCreated Kind = "tag_created"
	// KindReleasePublished is a release created by a user.
	KindReleasePublished Kind = "release_published"
	// KindMergeRequestOpened is a merge request opened by its author.
	KindMergeRequestOpened Kind = "merge_request_opened"
	// KindMergeRequestMerged is a merge request merged, credited to the user
	// who merged it.
	KindMergeRequestMerged Kind = "merge_request_merged"
	// KindMergeRequestApproved is a merge request approval.
	KindMergeRequestApproved Kind = "merge_request_approved"
	// KindMergeRequestMergedFast is a merge request merged soon after it was
	// opened. It accompanies a KindMergeRequestMerged event.
	KindMergeRequestMergedFast Kind = "merge_request_merged_fast"
	// KindMergeRequestLanded is a merge request merged, credited to its
	// author. It accompanies a KindMergeRequestMerged event and does not
	// count as activity on the day it happened.
	KindMergeRequestLanded Kind = "merge_request_landed"
	// KindMergeRequestClosed is a merge request closed without merging.
	KindMergeRequestClosed Kind = "merge_request_closed"
	// KindDiscussionResolved is a review discussion resolved by a user.
	KindDiscussionResolved Kind = "discussion_resolved"
	// KindIssueOpened is an issue opened by its author.
	KindIssueOpened Kind = "issue_opened"
	// KindIssueClosed is an issue closed.
	KindIssueClosed Kind = "issue_closed"
	// KindIncidentClosed is a closed issue of type incident. It accompanies a
	// KindIssueClosed event.
	KindIncidentClosed Kind = "incident_closed"
	// KindVulnerabilityResolved is a vulnerability resolved by a user.
	KindVulnerabilityResolved Kind = "vulnerability_resolved"
	// KindMilestoneClosed is a project milestone closed by a user.
	KindMilestoneClosed Kind = "milestone_closed"
	// KindComment is a user note on an issue, merge request, commit or
	// snippet.
	KindComment Kind = "comment"
	// KindReviewComment is a comment on a line of a merge request diff. It
	// accompanies a KindComment event.
	KindReviewComment Kind = "review_comment"
	// KindPipelineRun is a pipeline that ran, whatever its outcome.
	KindPipelineRun Kind = "pipeline_run"
	// KindPipelineSucceeded is a successful pipeline. It accompanies a
	// KindPipelineRun event.
	KindPipelineSucceeded Kind = "pipeline_succeeded"
	// KindPipelineFailed is a failed pipeline. It accompanies a
	// KindPipelineRun event.
	KindPipelineFailed Kind = "pipeline_failed"
	// KindPipelineFixed is a successful pipeline on a ref whose previous
	// finished pipeline failed. It accompanies a KindPipelineSucceeded event.
	KindPipelineFixed Kind = "pipeline_fixed"
	// KindJobRun is a CI job that ran, whatever its outcome.
	KindJobRun Kind = "job_run"
	// KindDeployment is a deployment to an environment, whatever its
	// outcome.
	KindDeployment Kind = "deployment"
	// KindDeploymentSucceeded is a successful deployment. It accompanies a
	// KindDeployment event.
	KindDeploymentSucceeded Kind = "deployment_succeeded"
	// KindEmojiAwarded is an emoji reaction added by a user.
	KindEmojiAwarded Kind = "emoji_awarded"
	// KindWikiPageCreated is a wiki page created by a user.
	KindWikiPageCreated Kind = "wiki_page_created"
)

// Event is one thing one user did, at one point in time.
type Event struct {
	// OccurredAt is when the activity happened on GitLab.
	OccurredAt time.Time
	// Kind is what happened.
	Kind Kind
	// DedupKey identifies the activity uniquely across observations. It is
	// derived from GitLab identifiers, so every producer derives the same
	// key for the same activity.
	DedupKey string
	// ActorUsername is the acting user's GitLab username.
	ActorUsername string
	// ActorAvatarURL is the acting user's avatar URL, empty if unknown.
	ActorAvatarURL string
	// ActorID is the acting user's GitLab user ID.
	ActorID int64
	// ProjectID is the GitLab project the activity happened in, or 0.
	ProjectID int64
	// Count is how many occurrences the event represents. Zero means one.
	Count int64
}

// Weight returns the number of occurrences the event counts for.
func (e *Event) Weight() int64 {
	if e.Count <= 0 {
		return 1
	}

	return e.Count
}

// Processor consumes normalized activity. Processing the same DedupKey
// twice must not count it twice.
type Processor interface {
	Process(ctx context.Context, event *Event) error
}

// BatchProcessor is a Processor that can also process events together, in
// order. On error it has processed none of them.
type BatchProcessor interface {
	Processor
	ProcessBatch(ctx context.Context, events []Event) error
}

// ProcessorFunc adapts a function to Processor.
type ProcessorFunc func(ctx context.Context, event *Event) error

// Process calls f.
func (f ProcessorFunc) Process(ctx context.Context, event *Event) error {
	return f(ctx, event)
}
