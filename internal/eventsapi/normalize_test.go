package eventsapi

import (
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// kindsOf reduces normalized activity to the kinds and weights a case
// cares about, so table expectations stay readable.
type kindWeight struct {
	kind   activity.Kind
	weight int64
}

func kindsOf(activities []activity.Event) []kindWeight {
	out := make([]kindWeight, 0, len(activities))
	for _, event := range activities {
		out = append(out, kindWeight{kind: event.Kind, weight: event.Weight()})
	}

	return out
}

func TestNormalizeProjectEvent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		event *gitlab.ProjectEvent
		want  []kindWeight
	}{
		{
			name: "push to an existing branch counts the push, not its commits",
			event: &gitlab.ProjectEvent{
				ID: 1, AuthorID: 10, ActionName: "pushed to",
				PushData: gitlab.ProjectEventPushData{Action: "pushed", RefType: "branch", CommitCount: 4},
			},
			want: []kindWeight{{activity.KindPush, 1}},
		},
		{
			name: "push creating a branch counts the branch",
			event: &gitlab.ProjectEvent{
				ID: 2, AuthorID: 10, ActionName: "pushed new",
				PushData: gitlab.ProjectEventPushData{Action: "created", RefType: "branch", CommitCount: 2},
			},
			want: []kindWeight{{activity.KindPush, 1}, {activity.KindBranchCreated, 1}},
		},
		{
			name: "push creating a tag",
			event: &gitlab.ProjectEvent{
				ID: 3, AuthorID: 10, ActionName: "pushed new",
				PushData: gitlab.ProjectEventPushData{Action: "created", RefType: "tag"},
			},
			want: []kindWeight{{activity.KindPush, 1}, {activity.KindTagCreated, 1}},
		},
		{
			name: "deleting a branch is still a push, but nothing was created",
			event: &gitlab.ProjectEvent{
				ID: 4, AuthorID: 10, ActionName: "deleted",
				PushData: gitlab.ProjectEventPushData{Action: "removed", RefType: "branch"},
			},
			want: []kindWeight{{activity.KindPush, 1}},
		},
		{
			name: "push GitLab 19 reports against the project as its target",
			event: &gitlab.ProjectEvent{
				ID: 17, AuthorID: 10, ActionName: "pushed new", TargetType: "Project",
				PushData: gitlab.ProjectEventPushData{Action: "created", RefType: "branch", CommitCount: 1},
			},
			want: []kindWeight{{activity.KindPush, 1}, {activity.KindBranchCreated, 1}},
		},
		{
			name:  "an event with neither a target type nor a ref is not a push",
			event: &gitlab.ProjectEvent{ID: 16, AuthorID: 10, ActionName: "joined"},
			want:  []kindWeight{},
		},
		{
			name:  "merge request opened",
			event: &gitlab.ProjectEvent{ID: 5, AuthorID: 10, TargetType: "MergeRequest", ActionName: "opened"},
			want:  []kindWeight{{activity.KindMergeRequestOpened, 1}},
		},
		{
			name:  "merge request merged, which GitLab calls accepted",
			event: &gitlab.ProjectEvent{ID: 6, AuthorID: 10, TargetType: "MergeRequest", ActionName: "accepted"},
			want:  []kindWeight{{activity.KindMergeRequestMerged, 1}},
		},
		{
			name:  "merge request approved",
			event: &gitlab.ProjectEvent{ID: 7, AuthorID: 10, TargetType: "MergeRequest", ActionName: "approved"},
			want:  []kindWeight{{activity.KindMergeRequestApproved, 1}},
		},
		{
			name:  "merge request closed without merging",
			event: &gitlab.ProjectEvent{ID: 8, AuthorID: 10, TargetType: "MergeRequest", ActionName: "closed"},
			want:  []kindWeight{{activity.KindMergeRequestClosed, 1}},
		},
		{
			name:  "issue opened",
			event: &gitlab.ProjectEvent{ID: 9, AuthorID: 10, TargetType: "Issue", ActionName: "opened"},
			want:  []kindWeight{{activity.KindIssueOpened, 1}},
		},
		{
			name:  "work item closed, the newer spelling of an issue",
			event: &gitlab.ProjectEvent{ID: 10, AuthorID: 10, TargetType: "WorkItem", ActionName: "closed"},
			want:  []kindWeight{{activity.KindIssueClosed, 1}},
		},
		{
			name:  "comment on a discussion",
			event: &gitlab.ProjectEvent{ID: 11, AuthorID: 10, TargetType: "DiscussionNote", ActionName: "commented on"},
			want:  []kindWeight{{activity.KindComment, 1}},
		},
		{
			name: "system note is GitLab talking to itself, not engagement",
			event: &gitlab.ProjectEvent{
				ID: 12, AuthorID: 10, TargetType: "Note", ActionName: "commented on",
				Note: gitlab.ProjectEventNote{System: true},
			},
			want: []kindWeight{},
		},
		{
			name:  "reopening is not tracked",
			event: &gitlab.ProjectEvent{ID: 13, AuthorID: 10, TargetType: "Issue", ActionName: "reopened"},
			want:  []kindWeight{},
		},
		{
			name:  "opening a milestone is not tracked",
			event: &gitlab.ProjectEvent{ID: 14, AuthorID: 10, TargetType: "Milestone", ActionName: "opened"},
			want:  []kindWeight{},
		},
		{
			name:  "closing a milestone",
			event: &gitlab.ProjectEvent{ID: 16, AuthorID: 10, TargetType: "Milestone", ActionName: "closed"},
			want:  []kindWeight{{activity.KindMilestoneClosed, 1}},
		},
		{
			name:  "authorless activity has nobody to award",
			event: &gitlab.ProjectEvent{ID: 15, TargetType: "Issue", ActionName: "opened"},
			want:  []kindWeight{},
		},
		{
			name:  "nil event",
			event: nil,
			want:  []kindWeight{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := kindsOf(NormalizeProjectEvent(tc.event))

			if len(got) != len(tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, got)
			}

			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("activity %d: expected %v, got %v", i, tc.want[i], got[i])
				}
			}
		})
	}
}

func TestNormalizeProjectEvent_DedupKeysAreStableAndPerKind(t *testing.T) {
	t.Parallel()

	event := &gitlab.ProjectEvent{
		ID: 42, AuthorID: 10, ActionName: "pushed new",
		PushData: gitlab.ProjectEventPushData{Action: "created", RefType: "branch", CommitCount: 2},
	}

	first := NormalizeProjectEvent(event)
	second := NormalizeProjectEvent(event)

	if len(first) != 2 {
		t.Fatalf("expected 2 activities, got %d", len(first))
	}

	keys := map[string]bool{}
	for _, event := range first {
		if keys[event.DedupKey] {
			t.Errorf("expected the activities of one push to be separately deduplicable, %q repeated", event.DedupKey)
		}

		keys[event.DedupKey] = true
	}

	for i := range first {
		if first[i].DedupKey != second[i].DedupKey {
			t.Errorf("expected a stable dedup key across observations, got %q then %q", first[i].DedupKey, second[i].DedupKey)
		}
	}
}

func TestNormalizeProjectEvent_CarriesActorAndTimestamp(t *testing.T) {
	t.Parallel()

	event := &gitlab.ProjectEvent{
		ID: 1, AuthorID: 10, ProjectID: 7, AuthorUsername: "alice",
		ActionName: "opened", TargetType: "Issue",
		CreatedAt: "2024-05-03T10:11:12.000Z",
	}

	activities := NormalizeProjectEvent(event)
	if len(activities) != 1 {
		t.Fatalf("expected 1 activity, got %d", len(activities))
	}

	got := activities[0]

	if got.ActorID != 10 || got.ActorUsername != "alice" || got.ProjectID != 7 {
		t.Errorf("expected the actor and project to be carried over, got %+v", got)
	}

	want := time.Date(2024, time.May, 3, 10, 11, 12, 0, time.UTC)
	if !got.OccurredAt.Equal(want) {
		t.Errorf("expected %s, got %s", want, got.OccurredAt)
	}
}

func TestNormalizeProjectEvent_FallsBackToTheEmbeddedAuthorUsername(t *testing.T) {
	t.Parallel()

	event := &gitlab.ProjectEvent{
		ID: 1, AuthorID: 10, ActionName: "opened", TargetType: "Issue",
		Author: gitlab.BasicUser{ID: 10, Username: "bob"},
	}

	activities := NormalizeProjectEvent(event)
	if len(activities) != 1 {
		t.Fatalf("expected 1 activity, got %d", len(activities))
	}

	if activities[0].ActorUsername != "bob" {
		t.Errorf("expected the embedded author's username, got %q", activities[0].ActorUsername)
	}
}

func TestNormalizeProjectEvent_CarriesTheAuthorsAvatar(t *testing.T) {
	t.Parallel()

	const avatar = "https://gitlab.example.com/uploads/bob.png"

	event := &gitlab.ProjectEvent{
		ID: 1, AuthorID: 10, ActionName: "opened", TargetType: "Issue",
		Author: gitlab.BasicUser{ID: 10, Username: "bob", AvatarURL: avatar},
	}

	activities := NormalizeProjectEvent(event)
	if len(activities) != 1 || activities[0].ActorAvatarURL != avatar {
		t.Fatalf("expected the author's avatar on the activity, got %+v", activities)
	}

	pipeline := NormalizePipeline(&gitlab.Pipeline{ID: 1, User: &gitlab.BasicUser{ID: 10, AvatarURL: avatar}})
	if len(pipeline) == 0 || pipeline[0].ActorAvatarURL != avatar {
		t.Fatalf("expected the triggering user's avatar on the pipeline, got %+v", pipeline)
	}
}

func TestNormalizeProjectEvent_UnparseableTimestampKeepsTheActivity(t *testing.T) {
	t.Parallel()

	event := &gitlab.ProjectEvent{
		ID: 1, AuthorID: 10, ActionName: "opened", TargetType: "Issue",
		CreatedAt: "not a timestamp",
	}

	activities := NormalizeProjectEvent(event)
	if len(activities) != 1 {
		t.Fatalf("expected the activity to survive an unreadable timestamp, got %d", len(activities))
	}

	if !activities[0].OccurredAt.IsZero() {
		t.Errorf("expected the zero time, got %s", activities[0].OccurredAt)
	}
}
