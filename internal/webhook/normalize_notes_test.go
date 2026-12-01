package webhook

import (
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

func TestNormalize_CommentsOnEveryNoteableCount(t *testing.T) {
	t.Parallel()

	attrs := func(id int64) gitlab.CommitCommentEventObjectAttributes {
		return gitlab.CommitCommentEventObjectAttributes{
			ID: id, AuthorID: 10, ProjectID: 1, CreatedAt: "2026-03-01 09:00:00 UTC",
		}
	}

	events := normalize(&gitlab.CommitCommentEvent{
		User: &gitlab.User{ID: 10, Username: "alice"}, ProjectID: 1, ObjectAttributes: attrs(1),
	}, receivedAt)
	if len(events) != 1 || events[0].Kind != activity.KindComment {
		t.Errorf("expected a commit comment to count, got %v", kindsOf(events))
	}

	merge := normalize(&gitlab.MergeCommentEvent{
		User: &gitlab.EventUser{ID: 10, Username: "alice"}, ProjectID: 1,
		ObjectAttributes: gitlab.MergeCommentEventObjectAttributes{
			ID: 2, AuthorID: 10, ProjectID: 1, CreatedAt: "2026-03-01 09:00:00 UTC",
		},
	}, receivedAt)
	if len(merge) != 1 || merge[0].Kind != activity.KindComment {
		t.Errorf("expected a merge request comment to count, got %v", kindsOf(merge))
	}
}

func TestNormalize_SystemNotesAreNotEngagement(t *testing.T) {
	t.Parallel()

	events := normalize(&gitlab.IssueCommentEvent{
		User: &gitlab.User{ID: 10, Username: "alice"}, ProjectID: 1,
		ObjectAttributes: gitlab.IssueCommentEventObjectAttributes{
			ID: 3, AuthorID: 10, ProjectID: 1, System: true,
		},
	}, receivedAt)

	if len(events) != 0 {
		t.Errorf("expected GitLab's own state narration not to count as a comment, got %v", kindsOf(events))
	}
}

func resolvedNote(resolvedBy int64, byPush bool) *gitlab.MergeCommentEvent {
	return &gitlab.MergeCommentEvent{
		User: &gitlab.EventUser{ID: 10, Username: "alice"}, ProjectID: 1,
		ObjectAttributes: gitlab.MergeCommentEventObjectAttributes{
			ID: 7, AuthorID: 20, ProjectID: 1, DiscussionID: "abc123",
			CreatedAt:  "2026-03-01 09:00:00 UTC",
			ResolvedAt: "2026-03-02 11:00:00 UTC", ResolvedByID: resolvedBy, ResolvedByPush: byPush,
		},
	}
}

func TestNormalize_ResolvingADiscussionCountsForTheResolver(t *testing.T) {
	t.Parallel()

	events := normalize(resolvedNote(10, false), receivedAt)

	resolved := findKind(t, events, activity.KindDiscussionResolved)
	if resolved.ActorID != 10 || resolved.ActorUsername != "alice" {
		t.Errorf("expected the resolution credited to who resolved it, got %d/%q",
			resolved.ActorID, resolved.ActorUsername)
	}

	if resolved.DedupKey != "discussion:abc123:resolved" {
		t.Errorf("expected the resolution keyed on the discussion, got %q", resolved.DedupKey)
	}

	// The comment itself still counts, and still belongs to its author
	// rather than to whoever resolved the thread.
	comment := findKind(t, events, activity.KindComment)
	if comment.ActorID != 20 {
		t.Errorf("expected the comment to stay with its author, got user %d", comment.ActorID)
	}
}

func TestNormalize_UsernamesGoOnlyToTheActorTheyBelongTo(t *testing.T) {
	t.Parallel()

	// alice resolving user 20's thread redelivers user 20's note with alice
	// as the payload user; naming the note's author "alice" would rename
	// user 20's row after her.
	events := normalize(resolvedNote(10, false), receivedAt)

	if got := findKind(t, events, activity.KindComment).ActorUsername; got != "" {
		t.Errorf("expected no username for a comment whose author the payload does not describe, got %q", got)
	}

	// A thread resolved earlier by user 30, redelivered because alice edited it.
	edited := normalize(resolvedNote(30, false), receivedAt)

	if got := findKind(t, edited, activity.KindDiscussionResolved).ActorUsername; got != "" {
		t.Errorf("expected no username for a resolver the payload does not describe, got %q", got)
	}

	issue := normalize(&gitlab.IssueCommentEvent{
		User: &gitlab.User{ID: 10, Username: "alice"}, ProjectID: 1,
		ObjectAttributes: gitlab.IssueCommentEventObjectAttributes{ID: 4, AuthorID: 20, ProjectID: 1},
	}, receivedAt)

	if got := issue[0].ActorUsername; got != "" {
		t.Errorf("expected no username for an issue comment by somebody else, got %q", got)
	}
}

func TestNormalize_AvatarsGoOnlyToTheActorTheyBelongTo(t *testing.T) {
	t.Parallel()

	note := resolvedNote(10, false)
	note.User.AvatarURL = "https://gitlab.example.com/uploads/alice.png"

	events := normalize(note, receivedAt)

	if got := findKind(t, events, activity.KindDiscussionResolved).ActorAvatarURL; got != note.User.AvatarURL {
		t.Errorf("expected the resolver's avatar on the resolution, got %q", got)
	}

	// The delivery is alice's doing, but the comment is user 20's.
	if got := findKind(t, events, activity.KindComment).ActorAvatarURL; got != "" {
		t.Errorf("expected no avatar for a comment whose author the payload does not describe, got %q", got)
	}

	push := normalize(&gitlab.PushEvent{
		UserID: 10, UserUsername: "alice", UserAvatar: note.User.AvatarURL, ProjectID: 1,
		Ref: "refs/heads/main", Before: "aaaa", After: "bbbb",
	}, receivedAt)

	if got := findKind(t, push, activity.KindPush).ActorAvatarURL; got != note.User.AvatarURL {
		t.Errorf("expected the pusher's avatar, got %q", got)
	}
}

func TestNormalize_DiscussionResolvedByAPushCountsLikeAClick(t *testing.T) {
	t.Parallel()

	events := normalize(resolvedNote(10, true), receivedAt)

	if findKind(t, events, activity.KindDiscussionResolved).ActorID != 10 {
		t.Error("expected a discussion resolved by a push to be credited to its resolver")
	}
}

func TestNormalize_UnresolvedNoteResolvesNothing(t *testing.T) {
	t.Parallel()

	events := normalize(resolvedNote(0, false), receivedAt)

	if len(events) != 1 || events[0].Kind != activity.KindComment {
		t.Errorf("expected an unresolved note to be a comment and nothing more, got %v", kindsOf(events))
	}
}

func TestNormalize_ResolutionsOfOneDiscussionShareTheirKey(t *testing.T) {
	t.Parallel()

	// GitLab redelivers the note as the thread is edited afterwards, each
	// delivery still carrying the resolution.
	first := normalize(resolvedNote(10, false), receivedAt)

	later := resolvedNote(10, false)
	later.ObjectAttributes.ID = 8

	second := normalize(later, receivedAt)

	if findKind(t, first, activity.KindDiscussionResolved).DedupKey !=
		findKind(t, second, activity.KindDiscussionResolved).DedupKey {
		t.Error("expected one discussion to be resolved once however many of its notes are delivered")
	}
}

func mergeNote(noteType string) *gitlab.MergeCommentEvent {
	return &gitlab.MergeCommentEvent{
		User: &gitlab.EventUser{ID: 10, Username: "alice"}, ProjectID: 1,
		ObjectAttributes: gitlab.MergeCommentEventObjectAttributes{
			ID: 8, AuthorID: 10, ProjectID: 1, Type: noteType, CreatedAt: "2026-03-04 11:00:00 UTC",
		},
	}
}

func TestNormalize_ADiffNoteIsAlsoAReviewComment(t *testing.T) {
	t.Parallel()

	events := normalize(mergeNote("DiffNote"), receivedAt)

	review := findKind(t, events, activity.KindReviewComment)
	if review.DedupKey != "note:8:review_comment" || review.ActorID != 10 {
		t.Errorf("expected alice's review comment keyed on the note, got %+v", review)
	}

	if findKind(t, events, activity.KindComment).DedupKey != "note:8" {
		t.Error("expected the note still counted as a comment")
	}
}

func TestNormalize_ACommentOffTheDiffIsNoReview(t *testing.T) {
	t.Parallel()

	for _, noteType := range []string{"", "DiscussionNote"} {
		for _, got := range normalize(mergeNote(noteType), receivedAt) {
			if got.Kind == activity.KindReviewComment {
				t.Errorf("type %q: expected no review comment", noteType)
			}
		}
	}
}

func TestNormalize_ASystemDiffNoteIsNoReview(t *testing.T) {
	t.Parallel()

	event := mergeNote("DiffNote")
	event.ObjectAttributes.System = true

	if events := normalize(event, receivedAt); len(events) != 0 {
		t.Errorf("expected GitLab's own narration to count for nothing, got %v", kindsOf(events))
	}
}
