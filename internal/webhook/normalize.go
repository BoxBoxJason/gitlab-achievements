package webhook

import (
	"fmt"
	"strings"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// Merge request and issue webhook actions (object_attributes.action).
const (
	actionOpen  = "open"
	actionClose = "close"
	actionMerge = "merge"
	// actionApproval is one user approving a merge request, and actionApproved
	// the merge request becoming fully approved. Both map onto one activity.
	actionApproval = "approval"
	actionApproved = "approved"
	// actionUpdate is any other merge request change, including a thread
	// being resolved on GitLab 19.5 (see resolutionCandidate).
	actionUpdate = "update"
)

// Emoji, release and wiki page actions.
const (
	// emojiActionAward is a reaction being added, reported as the payload's
	// event_type or, as a fallback, object_attributes.action.
	emojiActionAward = "award"
	// releaseActionCreate is a release being created.
	releaseActionCreate = "create"
	// wikiActionCreate is a wiki page being created.
	wikiActionCreate = "create"
)

// issueTypeIncident is the object_attributes.type of an incident.
const issueTypeIncident = "Incident"

// diffNoteType is the type of a note left on a line of a diff.
const diffNoteType = "DiffNote"

// fastMergeWindow is how soon after being opened a merge request has to be
// merged to count as fast.
const fastMergeWindow = time.Hour

// nullSHA is a push's before SHA when the ref did not exist, or after SHA
// when it was deleted.
const nullSHA = "0000000000000000000000000000000000000000"

// branchRefPrefix is the ref prefix of branch pushes.
const branchRefPrefix = "refs/heads/"

// normalize translates one parsed webhook payload into the normalized
// activities it represents, if any. receivedAt dates the activities whose
// payload carries no usable timestamp, including every push.
func normalize(event any, receivedAt time.Time) []activity.Event {
	switch payload := event.(type) {
	case *gitlab.PushEvent:
		return normalizePush(payload, receivedAt)
	case *gitlab.TagEvent:
		return normalizeTagPush(payload, receivedAt)
	case *gitlab.MergeEvent:
		return normalizeMergeRequest(payload, receivedAt)
	case *gitlab.IssueEvent:
		return normalizeIssue(payload, receivedAt)
	case *gitlab.PipelineEvent:
		return normalizePipeline(payload, receivedAt)
	case *gitlab.JobEvent:
		return normalizeJob(payload, receivedAt)
	case *gitlab.DeploymentEvent:
		return normalizeDeployment(payload, receivedAt)
	case *gitlab.EmojiEvent:
		return normalizeEmoji(payload, receivedAt)
	case *gitlab.WikiPageEvent:
		return normalizeWikiPage(payload, receivedAt)
	}

	return normalizeComment(event, receivedAt)
}

// normalizeComment handles the four comment event types.
func normalizeComment(event any, receivedAt time.Time) []activity.Event {
	switch payload := event.(type) {
	case *gitlab.CommitCommentEvent:
		if payload == nil {
			return nil
		}

		attrs := payload.ObjectAttributes
		who := userActor(payload.User, attrs.AuthorID)

		return normalizeNote(&note{
			id: attrs.ID, authorID: attrs.AuthorID, username: who.username, avatarURL: who.avatarURL,
			projectID: payload.ProjectID, createdAt: attrs.CreatedAt, system: attrs.System,
		}, receivedAt)
	case *gitlab.IssueCommentEvent:
		if payload == nil {
			return nil
		}

		attrs := payload.ObjectAttributes
		who := userActor(payload.User, attrs.AuthorID)

		return normalizeNote(&note{
			id: attrs.ID, authorID: attrs.AuthorID, username: who.username, avatarURL: who.avatarURL,
			projectID: payload.ProjectID, createdAt: attrs.CreatedAt, system: attrs.System,
		}, receivedAt)
	case *gitlab.MergeCommentEvent:
		if payload == nil {
			return nil
		}

		attrs := payload.ObjectAttributes
		who := eventUserActor(payload.User, attrs.AuthorID)

		activities := normalizeNote(&note{
			id: attrs.ID, authorID: attrs.AuthorID, username: who.username, avatarURL: who.avatarURL,
			projectID: payload.ProjectID, createdAt: attrs.CreatedAt, system: attrs.System,
		}, receivedAt)

		activities = append(activities, reviewComment(attrs.Type, activities)...)

		// Only merge request notes carry resolution fields.
		return append(activities, normalizeResolution(payload, receivedAt)...)
	case *gitlab.SnippetCommentEvent:
		if payload == nil {
			return nil
		}

		attrs := payload.ObjectAttributes
		who := eventUserActor(payload.User, attrs.AuthorID)

		return normalizeNote(&note{
			id: attrs.ID, authorID: attrs.AuthorID, username: who.username, avatarURL: who.avatarURL,
			projectID: payload.ProjectID, createdAt: attrs.CreatedAt, system: attrs.System,
		}, receivedAt)
	}

	return nil
}

// normalizePush derives the activities a branch push represents: the push
// and the branch it created, if any. A branch deletion counts as a push.
// Pushes without a user are dropped. Commits are counted by authoredCommits.
func normalizePush(event *gitlab.PushEvent, receivedAt time.Time) []activity.Event {
	if event == nil || event.UserID == 0 {
		return nil
	}

	base := pushBase(event, receivedAt)
	activities := []activity.Event{activityFrom(&base, activity.KindPush, 1)}

	if event.Before == nullSHA && event.After != nullSHA && strings.HasPrefix(event.Ref, branchRefPrefix) {
		activities = append(activities, activityFrom(&base, activity.KindBranchCreated, 1))
	}

	return activities
}

// pushBase returns the fields every activity derived from a branch push
// shares.
func pushBase(event *gitlab.PushEvent, receivedAt time.Time) activity.Event {
	return activity.Event{
		OccurredAt: receivedAt,
		// The ref is part of the key, as creating two branches at the same
		// commit produces otherwise identical pushes.
		DedupKey:       fmt.Sprintf("push:%d:%s:%s", event.ProjectID, event.Ref, event.After),
		ActorUsername:  event.UserUsername,
		ActorAvatarURL: event.UserAvatar,
		ActorID:        event.UserID,
		ProjectID:      event.ProjectID,
	}
}

// normalizeTagPush derives the activities a tag push represents: the push
// and the tag it created. Tag pushes count no commits.
func normalizeTagPush(event *gitlab.TagEvent, receivedAt time.Time) []activity.Event {
	if event == nil || event.UserID == 0 {
		return nil
	}

	base := activity.Event{
		OccurredAt:     receivedAt,
		DedupKey:       fmt.Sprintf("tag_push:%d:%s:%s", event.ProjectID, event.Ref, event.After),
		ActorUsername:  event.UserUsername,
		ActorAvatarURL: event.UserAvatar,
		ActorID:        event.UserID,
		ProjectID:      event.ProjectID,
	}

	activities := []activity.Event{activityFrom(&base, activity.KindPush, 1)}

	if event.Before == nullSHA && event.After != nullSHA {
		activities = append(activities, activityFrom(&base, activity.KindTagCreated, 1))
	}

	return activities
}

// normalizeIssue maps an issue event's action onto the activity it
// represents. Closing an incident also counts as KindIncidentClosed.
//
// Proof: KEY-7 in _proofs/Proofs/Events/DedupKeys.lean.
func normalizeIssue(event *gitlab.IssueEvent, receivedAt time.Time) []activity.Event {
	if event == nil || event.User == nil || event.User.ID == 0 {
		return nil
	}

	attrs := event.ObjectAttributes

	var (
		kind   activity.Kind
		suffix string
	)

	switch attrs.Action {
	case actionOpen:
		kind, suffix = activity.KindIssueOpened, "opened"
	case actionClose:
		kind, suffix = activity.KindIssueClosed, "closed"
	default:
		return nil
	}

	occurredAt := attrs.UpdatedAt
	if kind == activity.KindIssueOpened {
		occurredAt = attrs.CreatedAt
	}

	base := activity.Event{
		OccurredAt:     parseActionTime(occurredAt, receivedAt),
		Kind:           kind,
		DedupKey:       fmt.Sprintf("issue:%d:%s", attrs.ID, suffix),
		ActorUsername:  event.User.Username,
		ActorAvatarURL: event.User.AvatarURL,
		ActorID:        event.User.ID,
		ProjectID:      attrs.ProjectID,
		Count:          1,
	}

	if kind == activity.KindIssueClosed && strings.EqualFold(attrs.Type, issueTypeIncident) {
		return []activity.Event{base, activityFrom(&base, activity.KindIncidentClosed, 1)}
	}

	return []activity.Event{base}
}
