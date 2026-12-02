package webhook

import (
	"fmt"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// normalizeMergeRequest maps a merge request event's action onto the
// activity it represents, credited to the user who performed the action.
func normalizeMergeRequest(event *gitlab.MergeEvent, receivedAt time.Time) []activity.Event {
	if event == nil || event.User == nil || event.User.ID == 0 {
		return nil
	}

	attrs := event.ObjectAttributes

	kind, suffix, ok := mergeRequestKind(attrs.Action)
	if !ok {
		return nil
	}

	// An approval key is scoped to the approver.
	key := fmt.Sprintf("merge_request:%d:%s", attrs.ID, suffix)
	if kind == activity.KindMergeRequestApproved {
		key = fmt.Sprintf("merge_request:%d:%s:%d", attrs.ID, suffix, event.User.ID)
	}

	occurredAt := attrs.UpdatedAt
	if kind == activity.KindMergeRequestOpened {
		occurredAt = attrs.CreatedAt
	}

	base := activity.Event{
		OccurredAt:     parseActionTime(occurredAt, receivedAt),
		Kind:           kind,
		DedupKey:       key,
		ActorUsername:  event.User.Username,
		ActorAvatarURL: event.User.AvatarURL,
		ActorID:        event.User.ID,
		ProjectID:      attrs.TargetProjectID,
		Count:          1,
	}

	if kind != activity.KindMergeRequestMerged {
		return []activity.Event{base}
	}

	return append([]activity.Event{base}, mergeFollowUps(event, &base)...)
}

// mergeFollowUps derives what a merge implies besides the merge itself: a
// fast merge, credited to the merger, and the landing, credited to the
// author.
func mergeFollowUps(event *gitlab.MergeEvent, merged *activity.Event) []activity.Event {
	attrs := event.ObjectAttributes

	var activities []activity.Event

	if mergedFast(attrs.CreatedAt, attrs.UpdatedAt) {
		fast := *merged
		fast.Kind = activity.KindMergeRequestMergedFast
		fast.DedupKey = fmt.Sprintf("merge_request:%d:merged_fast", attrs.ID)

		activities = append(activities, fast)
	}

	if attrs.AuthorID != 0 {
		activities = append(activities, landed(event, merged))
	}

	return activities
}

// landed credits a merged merge request to its author. The author's
// username and avatar are only known when they merged it themselves. The key
// matches eventsapi.NormalizeMergedMergeRequest's.
func landed(event *gitlab.MergeEvent, merged *activity.Event) activity.Event {
	authorID := event.ObjectAttributes.AuthorID

	author := *merged
	author.Kind = activity.KindMergeRequestLanded
	author.DedupKey = fmt.Sprintf("merge_request:%d:landed", event.ObjectAttributes.ID)
	author.ActorID = authorID
	who := eventUserActor(event.User, authorID)
	author.ActorUsername, author.ActorAvatarURL = who.username, who.avatarURL

	return author
}

// mergedFast reports whether a merge request was merged within
// fastMergeWindow of being opened. Both timestamps must parse.
func mergedFast(createdAt, mergedAt string) bool {
	created, createdKnown := parseTimestamp(createdAt)
	if !createdKnown {
		return false
	}

	merged, mergedKnown := parseTimestamp(mergedAt)
	if !mergedKnown {
		return false
	}

	elapsed := merged.Sub(created)

	return elapsed >= 0 && elapsed <= fastMergeWindow
}

// mergeRequestKind maps a merge request action onto its activity kind and
// the action name its dedup key carries.
func mergeRequestKind(action string) (activity.Kind, string, bool) {
	switch action {
	case actionOpen:
		return activity.KindMergeRequestOpened, "opened", true
	case actionMerge:
		return activity.KindMergeRequestMerged, "merged", true
	case actionClose:
		return activity.KindMergeRequestClosed, "closed", true
	case actionApproval, actionApproved:
		return activity.KindMergeRequestApproved, "approved", true
	}

	return "", "", false
}
