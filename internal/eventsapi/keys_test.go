package eventsapi

import (
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

func TestNormalizeProjectEvent_KeyShapes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		event *gitlab.ProjectEvent
		kind  activity.Kind
		want  string
	}{
		{
			name: "a push is keyed on the ref it moved and the commit it moved it to",
			event: &gitlab.ProjectEvent{
				ID: 1, ProjectID: 7, AuthorID: 10, ActionName: "pushed to",
				PushData: gitlab.ProjectEventPushData{
					Action: "pushed", RefType: "branch", Ref: "main", CommitTo: "abc",
				},
			},
			kind: activity.KindPush,
			want: "push:7:refs/heads/main:abc:push",
		},
		{
			name: "a tag push is keyed apart from a branch push",
			event: &gitlab.ProjectEvent{
				ID: 2, ProjectID: 7, AuthorID: 10, ActionName: "pushed new",
				PushData: gitlab.ProjectEventPushData{
					Action: "created", RefType: "tag", Ref: "v1", CommitTo: "abc",
				},
			},
			kind: activity.KindTagCreated,
			want: "tag_push:7:refs/tags/v1:abc:tag_created",
		},
		{
			name: "a branch named like a ref is qualified like any other",
			event: &gitlab.ProjectEvent{
				ID: 3, ProjectID: 7, AuthorID: 10, ActionName: "pushed to",
				PushData: gitlab.ProjectEventPushData{
					Action: "pushed", RefType: "branch", Ref: "refs/x", CommitTo: "abc",
				},
			},
			kind: activity.KindPush,
			want: "push:7:refs/heads/refs/x:abc:push",
		},
		{
			name: "a merge request is keyed on the merge request, not on the event",
			event: &gitlab.ProjectEvent{
				ID: 4, ProjectID: 7, AuthorID: 10,
				TargetType: "MergeRequest", TargetID: 3300, ActionName: "accepted",
			},
			kind: activity.KindMergeRequestMerged,
			want: "merge_request:3300:merged",
		},
		{
			name: "an issue is keyed on the issue",
			event: &gitlab.ProjectEvent{
				ID: 5, ProjectID: 7, AuthorID: 10,
				TargetType: "Issue", TargetID: 4400, ActionName: "opened",
			},
			kind: activity.KindIssueOpened,
			want: "issue:4400:opened",
		},
		{
			name: "a milestone is keyed on the milestone",
			event: &gitlab.ProjectEvent{
				ID: 8, ProjectID: 7, AuthorID: 10,
				TargetType: "Milestone", TargetID: 6600, ActionName: "closed",
			},
			kind: activity.KindMilestoneClosed,
			want: "milestone:6600:closed",
		},
		{
			name: "a comment is keyed on the note",
			event: &gitlab.ProjectEvent{
				ID: 6, ProjectID: 7, AuthorID: 10,
				TargetType: "Note", TargetID: 5500, ActionName: "commented on",
				Note: gitlab.ProjectEventNote{ID: 5500},
			},
			kind: activity.KindComment,
			want: "note:5500",
		},
		{
			name: "a note reported without an id of its own falls back to the target",
			event: &gitlab.ProjectEvent{
				ID: 7, ProjectID: 7, AuthorID: 10,
				TargetType: "Note", TargetID: 5501, ActionName: "commented on",
			},
			kind: activity.KindComment,
			want: "note:5501",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			for _, got := range NormalizeProjectEvent(tc.event) {
				if got.Kind != tc.kind {
					continue
				}

				if got.DedupKey != tc.want {
					t.Errorf("expected %q, got %q", tc.want, got.DedupKey)
				}

				return
			}

			t.Fatalf("expected a %q activity, got %v", tc.kind, kindsOf(NormalizeProjectEvent(tc.event)))
		})
	}
}

func TestNormalizeProjectEvent_TagPushCountsNoCommits(t *testing.T) {
	t.Parallel()

	activities := NormalizeProjectEvent(&gitlab.ProjectEvent{
		ID: 1, ProjectID: 7, AuthorID: 10, ActionName: "pushed new",
		PushData: gitlab.ProjectEventPushData{
			Action: "created", RefType: "tag", Ref: "v1", CommitTo: "abc", CommitCount: 40,
		},
	})

	for _, got := range activities {
		if got.Kind == activity.KindCommit {
			t.Error("expected a tag to count no commits, it names ones an earlier push delivered")
		}
	}
}

func diffNoteEvent(noteableType string) *gitlab.ProjectEvent {
	return &gitlab.ProjectEvent{
		ID: 910, ProjectID: 7, AuthorID: 10, AuthorUsername: "alice",
		TargetType: "DiffNote", TargetID: 5501, ActionName: "commented on",
		Note: gitlab.ProjectEventNote{ID: 5501, NoteableType: noteableType},
	}
}

func TestNormalizeProjectEvent_AMergeRequestDiffNoteIsAReviewComment(t *testing.T) {
	t.Parallel()

	activities := NormalizeProjectEvent(diffNoteEvent("MergeRequest"))

	if len(activities) != 2 || activities[0].Kind != activity.KindComment || activities[1].Kind != activity.KindReviewComment {
		t.Fatalf("expected a comment and a review comment, got %v", kindsOf(activities))
	}

	if activities[1].DedupKey != "note:5501:review_comment" {
		t.Errorf("expected the review keyed on the note, got %q", activities[1].DedupKey)
	}
}

func TestNormalizeProjectEvent_ACommitDiffNoteIsOnlyAComment(t *testing.T) {
	t.Parallel()

	// The webhook path can't tell a commit's diff notes from its other
	// notes, so neither path counts them as reviews.
	activities := NormalizeProjectEvent(diffNoteEvent("Commit"))

	if len(activities) != 1 || activities[0].Kind != activity.KindComment {
		t.Errorf("expected only a comment, got %v", kindsOf(activities))
	}
}

func TestNormalizeProjectEvent_ADiscussionNoteIsNoReview(t *testing.T) {
	t.Parallel()

	event := diffNoteEvent("MergeRequest")
	event.TargetType = "DiscussionNote"

	if activities := NormalizeProjectEvent(event); len(activities) != 1 {
		t.Errorf("expected only a comment, got %v", kindsOf(activities))
	}
}
