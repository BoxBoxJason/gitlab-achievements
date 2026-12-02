package webhook

import (
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

func mergeEvent(action string) *gitlab.MergeEvent {
	return &gitlab.MergeEvent{
		User: &gitlab.EventUser{ID: 10, Username: "alice"},
		ObjectAttributes: gitlab.MergeEventObjectAttributes{
			ID: 55, TargetProjectID: 1, Action: action,
			// Each within maxActionSkew of receivedAt, and further apart
			// than fastMergeWindow, so a merge is not a fast one.
			CreatedAt: "2026-03-04 11:25:00 UTC",
			UpdatedAt: "2026-03-04 12:30:00 UTC",
		},
	}
}

func TestNormalize_MergeRequestActions(t *testing.T) {
	t.Parallel()

	cases := map[string]activity.Kind{
		"open":  activity.KindMergeRequestOpened,
		"merge": activity.KindMergeRequestMerged,
		"close": activity.KindMergeRequestClosed,
	}

	for action, want := range cases {
		events := normalize(mergeEvent(action), receivedAt)
		if len(events) != 1 || events[0].Kind != want {
			t.Errorf("action %q: expected %q, got %v", action, want, kindsOf(events))
		}
	}
}

func TestNormalize_MergeRequestUpdatesAreNotActivity(t *testing.T) {
	t.Parallel()

	for _, action := range []string{"update", "reopen", "unapproval", ""} {
		events := normalize(mergeEvent(action), receivedAt)
		if len(events) != 0 {
			t.Errorf("action %q: expected no activity, got %v", action, kindsOf(events))
		}
	}
}

func TestNormalize_MergeRequestApprovalIsCountedOncePerApprover(t *testing.T) {
	t.Parallel()

	// GitLab sends both "approval" (this user approved) and "approved" (the
	// merge request is now fully approved) for the approval that satisfies
	// the last rule. They are one user action and must collapse to one key.
	perUser := normalize(mergeEvent(actionApproval), receivedAt)
	fullyApproved := normalize(mergeEvent(actionApproved), receivedAt)

	if len(perUser) != 1 || perUser[0].Kind != activity.KindMergeRequestApproved {
		t.Fatalf("expected an approval activity, got %v", kindsOf(perUser))
	}

	if perUser[0].DedupKey != fullyApproved[0].DedupKey {
		t.Errorf("expected GitLab's paired approval deliveries to share a key, got %q and %q",
			perUser[0].DedupKey, fullyApproved[0].DedupKey)
	}
}

func TestNormalize_ASecondApproverIsCountedSeparately(t *testing.T) {
	t.Parallel()

	alice := normalize(mergeEvent(actionApproval), receivedAt)

	bobEvent := mergeEvent(actionApproval)
	bobEvent.User = &gitlab.EventUser{ID: 11, Username: "bob"}
	bob := normalize(bobEvent, receivedAt)

	if alice[0].DedupKey == bob[0].DedupKey {
		t.Errorf("expected each approver's approval to count, both keyed %q", alice[0].DedupKey)
	}
}

func TestNormalize_MergeRequestIsAttributedToWhoActedNotWhoAuthored(t *testing.T) {
	t.Parallel()

	event := mergeEvent("merge")
	event.ObjectAttributes.AuthorID = 99

	events := normalize(event, receivedAt)
	if events[0].ActorID != 10 {
		t.Errorf("expected the merging user (10), not the author (99), got %d", events[0].ActorID)
	}
}

func TestNormalize_MergeRequestOpenUsesItsCreationTime(t *testing.T) {
	t.Parallel()

	events := normalize(mergeEvent("open"), receivedAt)

	want := time.Date(2026, time.March, 4, 11, 25, 0, 0, time.UTC)
	if !events[0].OccurredAt.Equal(want) {
		t.Errorf("expected the merge request's creation time %v, got %v", want, events[0].OccurredAt)
	}
}

func TestNormalize_MergeRequestMergeUsesItsUpdateTime(t *testing.T) {
	t.Parallel()

	events := normalize(mergeEvent("merge"), receivedAt)

	want := time.Date(2026, time.March, 4, 12, 30, 0, 0, time.UTC)
	if !events[0].OccurredAt.Equal(want) {
		t.Errorf("expected the merge time %v, got %v", want, events[0].OccurredAt)
	}
}

// An Owner can backdate an issue or a comment through GitLab's API, and the
// hook reports the date they chose. Taken as is, a burst of them would be a
// streak of late nights.
func TestNormalize_ABackdatedActionIsDatedOnReceipt(t *testing.T) {
	t.Parallel()

	backdated := "2023-03-01T02:15:00+02:00"

	issue := normalize(&gitlab.IssueEvent{
		User: &gitlab.EventUser{ID: 10, Username: "alice"},
		ObjectAttributes: gitlab.IssueEventObjectAttributes{
			ID: 88, ProjectID: 1, Action: actionOpen, CreatedAt: backdated,
		},
	}, receivedAt)

	comment := normalize(&gitlab.IssueCommentEvent{
		User: &gitlab.User{ID: 10, Username: "alice"}, ProjectID: 1,
		ObjectAttributes: gitlab.IssueCommentEventObjectAttributes{
			ID: 3, AuthorID: 10, ProjectID: 1, CreatedAt: backdated,
		},
	}, receivedAt)

	closed := normalize(&gitlab.IssueEvent{
		User: &gitlab.EventUser{ID: 10, Username: "alice"},
		ObjectAttributes: gitlab.IssueEventObjectAttributes{
			ID: 88, ProjectID: 1, Action: actionClose, UpdatedAt: "2031-01-01T02:15:00Z",
		},
	}, receivedAt)

	for name, events := range map[string][]activity.Event{"issue": issue, "comment": comment, "closed issue": closed} {
		if len(events) != 1 {
			t.Fatalf("%s: expected one activity, got %v", name, kindsOf(events))
		}

		if !events[0].OccurredAt.Equal(receivedAt) {
			t.Errorf("%s: expected a timestamp far from the delivery replaced by it, got %v", name, events[0].OccurredAt)
		}
	}

	// The instance's clock is still the one the day criteria read.
	if _, offset := comment[0].OccurredAt.Zone(); offset != 2*60*60 {
		t.Errorf("expected the payload's offset kept, got %d", offset)
	}
}

func TestNormalize_AnActionDeliveredLateKeepsItsOwnTime(t *testing.T) {
	t.Parallel()

	written := receivedAt.Add(-40 * time.Minute)

	events := normalize(&gitlab.IssueCommentEvent{
		User: &gitlab.User{ID: 10, Username: "alice"}, ProjectID: 1,
		ObjectAttributes: gitlab.IssueCommentEventObjectAttributes{
			ID: 3, AuthorID: 10, ProjectID: 1, CreatedAt: written.Format(time.RFC3339),
		},
	}, receivedAt)

	if len(events) != 1 || !events[0].OccurredAt.Equal(written) {
		t.Fatalf("expected a comment delivered within the skew dated when written, got %v", events)
	}
}

func mergedAfter(gap time.Duration) *gitlab.MergeEvent {
	opened := time.Date(2026, time.March, 1, 9, 0, 0, 0, time.UTC)

	return &gitlab.MergeEvent{
		User: &gitlab.EventUser{ID: 10, Username: "alice"},
		ObjectAttributes: gitlab.MergeEventObjectAttributes{
			ID: 55, TargetProjectID: 1, Action: "merge",
			CreatedAt: opened.Format(time.RFC3339),
			UpdatedAt: opened.Add(gap).Format(time.RFC3339),
		},
	}
}

func TestNormalize_MergeWithinTheWindowAlsoCountsAsFast(t *testing.T) {
	t.Parallel()

	events := normalize(mergedAfter(30*time.Minute), receivedAt)

	if len(events) != 2 {
		t.Fatalf("expected the merge and the fast merge, got %v", kindsOf(events))
	}

	fast := findKind(t, events, activity.KindMergeRequestMergedFast)
	if fast.DedupKey != "merge_request:55:merged_fast" {
		t.Errorf("expected the fast merge to be keyed apart from the merge, got %q", fast.DedupKey)
	}

	if fast.ActorID != 10 {
		t.Errorf("expected the fast merge to be credited to whoever merged, got user %d", fast.ActorID)
	}
}

func TestNormalize_SlowMergeIsOnlyAMerge(t *testing.T) {
	t.Parallel()

	events := normalize(mergedAfter(3*time.Hour), receivedAt)

	if len(events) != 1 || events[0].Kind != activity.KindMergeRequestMerged {
		t.Errorf("expected a merge request merged hours later not to count as fast, got %v", kindsOf(events))
	}
}

func TestNormalize_FastMergeNeedsBothTimestampsToParse(t *testing.T) {
	t.Parallel()

	// parseEventTime substitutes the delivery time for a spelling it doesn't
	// know, and two substitutions are equal, which would score every merge on
	// such an instance as instantaneous.
	event := mergedAfter(30 * time.Minute)
	event.ObjectAttributes.CreatedAt = "last Tuesday"

	events := normalize(event, receivedAt)

	if len(events) != 1 || events[0].Kind != activity.KindMergeRequestMerged {
		t.Errorf("expected an unreadable opening time to yield no fast merge, got %v", kindsOf(events))
	}
}

func TestNormalize_AMergeLandsForItsAuthor(t *testing.T) {
	t.Parallel()

	event := mergeEvent("merge")
	event.ObjectAttributes.AuthorID = 99

	events := normalize(event, receivedAt)

	landed := findKind(t, events, activity.KindMergeRequestLanded)
	if landed.ActorID != 99 {
		t.Errorf("expected the landing credited to the author (99), got %d", landed.ActorID)
	}

	if landed.DedupKey != "merge_request:55:landed" {
		t.Errorf("expected the landing keyed apart from the merge, got %q", landed.DedupKey)
	}

	// The payload's user is the merger, so their name must not end up on
	// the author's row.
	if landed.ActorUsername != "" || landed.ActorAvatarURL != "" {
		t.Errorf("expected no profile borrowed from the merger, got %q/%q", landed.ActorUsername, landed.ActorAvatarURL)
	}

	if findKind(t, events, activity.KindMergeRequestMerged).ActorID != 10 {
		t.Error("expected the merge itself still credited to whoever merged")
	}
}

func TestNormalize_ASelfMergeLandsWithTheAuthorsProfile(t *testing.T) {
	t.Parallel()

	event := mergeEvent("merge")
	event.ObjectAttributes.AuthorID = 10

	landed := findKind(t, normalize(event, receivedAt), activity.KindMergeRequestLanded)
	if landed.ActorID != 10 || landed.ActorUsername != "alice" {
		t.Errorf("expected a self-merge to land for alice, got %d/%q", landed.ActorID, landed.ActorUsername)
	}
}

func TestNormalize_OnlyAMergeLands(t *testing.T) {
	t.Parallel()

	for _, action := range []string{"open", "close", "approval"} {
		event := mergeEvent(action)
		event.ObjectAttributes.AuthorID = 99

		for _, got := range normalize(event, receivedAt) {
			if got.Kind == activity.KindMergeRequestLanded {
				t.Errorf("action %q: expected nothing to land", action)
			}
		}
	}
}
