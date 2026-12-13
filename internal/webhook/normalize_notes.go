package webhook

import (
	"fmt"
	"reflect"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// note holds the fields shared by the four comment event types.
type note struct {
	username  string
	avatarURL string
	createdAt string
	id        int64
	authorID  int64
	projectID int64
	system    bool
}

// normalizeNote counts a user-written comment. System notes are ignored.
func normalizeNote(comment *note, receivedAt time.Time) []activity.Event {
	if comment.system || comment.authorID == 0 {
		return nil
	}

	return []activity.Event{{
		OccurredAt:     parseActionTime(comment.createdAt, receivedAt),
		Kind:           activity.KindComment,
		DedupKey:       fmt.Sprintf("note:%d", comment.id),
		ActorUsername:  comment.username,
		ActorAvatarURL: comment.avatarURL,
		ActorID:        comment.authorID,
		ProjectID:      comment.projectID,
		Count:          1,
	}}
}

// reviewComment derives a code review comment from a merge request note
// left on a line of the diff.
func reviewComment(noteType string, comment []activity.Event) []activity.Event {
	if noteType != diffNoteType || len(comment) == 0 {
		return nil
	}

	return []activity.Event{activityFrom(&comment[0], activity.KindReviewComment, 1)}
}

// normalizeResolution counts a review discussion resolved by a user, keyed
// on the discussion.
func normalizeResolution(event *gitlab.MergeCommentEvent, receivedAt time.Time) []activity.Event {
	attrs := event.ObjectAttributes

	if attrs.ResolvedAt == "" || attrs.ResolvedByID == 0 {
		return nil
	}

	// Fall back to the note ID if the discussion ID is missing.
	key := discussionResolvedKey(attrs.DiscussionID)
	if attrs.DiscussionID == "" {
		key = fmt.Sprintf("discussion:note:%d:resolved", attrs.ID)
	}

	who := eventUserActor(event.User, attrs.ResolvedByID)

	return []activity.Event{{
		OccurredAt:     parseEventTime(attrs.ResolvedAt, receivedAt),
		Kind:           activity.KindDiscussionResolved,
		DedupKey:       key,
		ActorUsername:  who.username,
		ActorAvatarURL: who.avatarURL,
		ActorID:        attrs.ResolvedByID,
		ProjectID:      attrs.ProjectID,
		Count:          1,
	}}
}

// discussionResolvedKey is the dedup key of a discussion's resolution.
func discussionResolvedKey(discussionID string) string {
	return fmt.Sprintf("discussion:%s:resolved", discussionID)
}

// normalizeDiscussions counts the resolved review discussions of one merge
// request. A discussion is resolved when all its resolvable notes are,
// credited to whoever resolved the last of them.
func normalizeDiscussions(discussions []*gitlab.Discussion, projectID int64, receivedAt time.Time) []activity.Event {
	var events []activity.Event

	for _, discussion := range discussions {
		if event, ok := normalizeDiscussion(discussion, projectID, receivedAt); ok {
			events = append(events, event)
		}
	}

	return events
}

// normalizeDiscussion turns one discussion into a resolution event, and
// reports false when the discussion is not fully resolved.
func normalizeDiscussion(discussion *gitlab.Discussion, projectID int64, receivedAt time.Time) (activity.Event, bool) {
	if discussion == nil || discussion.IndividualNote || discussion.ID == "" {
		return activity.Event{}, false
	}

	last := lastResolvedNote(discussion.Notes)
	if last == nil {
		return activity.Event{}, false
	}

	occurredAt := receivedAt
	if last.ResolvedAt != nil {
		occurredAt = *last.ResolvedAt
	}

	return activity.Event{
		OccurredAt:     occurredAt,
		Kind:           activity.KindDiscussionResolved,
		DedupKey:       discussionResolvedKey(discussion.ID),
		ActorUsername:  last.ResolvedBy.Username,
		ActorAvatarURL: last.ResolvedBy.AvatarURL,
		ActorID:        last.ResolvedBy.ID,
		ProjectID:      projectID,
		Count:          1,
	}, true
}

// lastResolvedNote returns the resolvable note resolved last, or nil when
// there is none or any resolvable note is still open.
//
// Proof: HOOK-DISC-1 in _proofs/Proofs/Webhook/Discussions.lean.
func lastResolvedNote(notes []*gitlab.Note) *gitlab.Note {
	var last *gitlab.Note

	for _, entry := range notes {
		if entry == nil || !entry.Resolvable {
			continue
		}

		if !entry.Resolved || entry.ResolvedBy.ID == 0 {
			return nil
		}

		if last == nil || entry.ResolvedAt != nil && (last.ResolvedAt == nil || entry.ResolvedAt.After(*last.ResolvedAt)) {
			last = entry
		}
	}

	return last
}

// resolutionCandidate reports whether a merge request hook warrants reading
// the merge request's discussions: an update without described changes (a
// thread being resolved on GitLab 19.5), a merge, or a close.
func resolutionCandidate(event *gitlab.MergeEvent) bool {
	if event == nil || event.ObjectAttributes.IID == 0 {
		return false
	}

	switch event.ObjectAttributes.Action {
	case actionMerge, actionClose:
		return true
	case actionUpdate:
	default:
		return false
	}

	changes := event.Changes
	changes.UpdatedAt = gitlab.EventChangesUpdatedAt{}
	changes.UpdatedByID = gitlab.EventChangesUpdatedByID{}

	return reflect.ValueOf(changes).IsZero()
}
