package webhook

import (
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// receivedAt is the fixed "now" the tests normalize against, so the
// fallback dating is assertable.
var receivedAt = time.Date(2026, time.March, 4, 12, 0, 0, 0, time.UTC)

func kindsOf(events []activity.Event) []activity.Kind {
	kinds := make([]activity.Kind, 0, len(events))
	for _, event := range events {
		kinds = append(kinds, event.Kind)
	}

	return kinds
}

func findKind(t *testing.T, events []activity.Event, kind activity.Kind) *activity.Event {
	t.Helper()

	for i := range events {
		if events[i].Kind == kind {
			return &events[i]
		}
	}

	t.Fatalf("expected a %q activity, got %v", kind, kindsOf(events))

	return nil
}

func TestNormalize_PushCountsThePushButNotItsCommits(t *testing.T) {
	t.Parallel()

	events := normalize(&gitlab.PushEvent{
		UserID: 10, UserUsername: "alice", ProjectID: 1,
		Ref:               "refs/heads/main",
		Before:            "aaaa",
		After:             "bbbb",
		TotalCommitsCount: 3,
	}, receivedAt)

	if len(events) != 1 {
		t.Fatalf("expected the push alone, its commits being credited by authorship, got %v", kindsOf(events))
	}

	push := findKind(t, events, activity.KindPush)
	if push.ActorID != 10 || push.ActorUsername != "alice" || push.ProjectID != 1 {
		t.Errorf("expected the pushing user and project to be carried, got %+v", push)
	}

	if !push.OccurredAt.Equal(receivedAt) {
		t.Errorf("expected a push with no timestamp of its own to be dated on receipt, got %v", push.OccurredAt)
	}
}

func TestNormalize_PushCreatingABranchCountsTheBranch(t *testing.T) {
	t.Parallel()

	events := normalize(&gitlab.PushEvent{
		UserID: 10, UserUsername: "alice", ProjectID: 1,
		Ref: "refs/heads/feature", Before: nullSHA, After: "bbbb",
		TotalCommitsCount: 1,
	}, receivedAt)

	findKind(t, events, activity.KindBranchCreated)
}

func TestNormalize_PushDeletingABranchCreatesNothing(t *testing.T) {
	t.Parallel()

	events := normalize(&gitlab.PushEvent{
		UserID: 10, UserUsername: "alice", ProjectID: 1,
		Ref: "refs/heads/feature", Before: "bbbb", After: nullSHA,
	}, receivedAt)

	for _, event := range events {
		if event.Kind == activity.KindBranchCreated {
			t.Errorf("expected deleting a branch not to count as creating one, got %v", kindsOf(events))
		}
	}
}

func TestNormalize_PushesToDifferentRefsAreCountedSeparately(t *testing.T) {
	t.Parallel()

	// Creating two branches at the same commit yields two pushes that are
	// identical except for the ref, so the ref has to be part of the key.
	first := normalize(&gitlab.PushEvent{
		UserID: 10, ProjectID: 1, Ref: "refs/heads/a", Before: nullSHA, After: "bbbb",
	}, receivedAt)
	second := normalize(&gitlab.PushEvent{
		UserID: 10, ProjectID: 1, Ref: "refs/heads/b", Before: nullSHA, After: "bbbb",
	}, receivedAt)

	if first[0].DedupKey == second[0].DedupKey {
		t.Errorf("expected pushes to different refs to have distinct dedup keys, both were %q", first[0].DedupKey)
	}
}

func TestNormalize_RedeliveredPushDedupesToTheSameKeys(t *testing.T) {
	t.Parallel()

	event := &gitlab.PushEvent{
		UserID: 10, ProjectID: 1, Ref: "refs/heads/main", Before: "aaaa", After: "bbbb",
		TotalCommitsCount: 2,
	}

	first := normalize(event, receivedAt)
	second := normalize(event, receivedAt.Add(time.Hour))

	for i := range first {
		if first[i].DedupKey != second[i].DedupKey {
			t.Errorf("expected a redelivery to reuse the dedup key, got %q then %q", first[i].DedupKey, second[i].DedupKey)
		}
	}
}

func TestNormalize_AuthorlessPushIsDropped(t *testing.T) {
	t.Parallel()

	events := normalize(&gitlab.PushEvent{ProjectID: 1, Ref: "refs/heads/main", After: "bbbb"}, receivedAt)
	if len(events) != 0 {
		t.Errorf("expected activity GitLab can't attribute to a user to be dropped, got %v", kindsOf(events))
	}
}

func TestNormalize_TagPushCountsTheTagButNotItsCommits(t *testing.T) {
	t.Parallel()

	events := normalize(&gitlab.TagEvent{
		UserID: 10, UserUsername: "alice", ProjectID: 1,
		Ref: "refs/tags/v1.0.0", Before: nullSHA, After: "bbbb",
		// A tag names commits an earlier branch push already delivered.
		TotalCommitsCount: 400,
	}, receivedAt)

	findKind(t, events, activity.KindTagCreated)
	findKind(t, events, activity.KindPush)

	for _, event := range events {
		if event.Kind == activity.KindCommit {
			t.Error("expected a tag push not to re-count the commits it points at")
		}
	}
}

func TestNormalize_IssueActions(t *testing.T) {
	t.Parallel()

	cases := map[string]activity.Kind{
		"open":  activity.KindIssueOpened,
		"close": activity.KindIssueClosed,
	}

	for action, want := range cases {
		events := normalize(&gitlab.IssueEvent{
			User: &gitlab.EventUser{ID: 10, Username: "alice"},
			ObjectAttributes: gitlab.IssueEventObjectAttributes{
				ID: 88, ProjectID: 1, Action: action,
				CreatedAt: "2026-03-01 09:00:00 UTC", UpdatedAt: "2026-03-02 10:00:00 UTC",
			},
		}, receivedAt)

		if len(events) != 1 || events[0].Kind != want {
			t.Errorf("action %q: expected %q, got %v", action, want, kindsOf(events))
		}
	}
}

func TestNormalize_ClosingAnIncidentAlsoCountsTheIncident(t *testing.T) {
	t.Parallel()

	incident := func(action, issueType string) []activity.Event {
		return normalize(&gitlab.IssueEvent{
			User: &gitlab.EventUser{ID: 10, Username: "alice"},
			ObjectAttributes: gitlab.IssueEventObjectAttributes{
				ID: 88, ProjectID: 1, Action: action, Type: issueType, UpdatedAt: "2026-03-04 11:30:00 UTC",
			},
		}, receivedAt)
	}

	closed := incident("close", "Incident")
	if len(closed) != 2 || closed[0].Kind != activity.KindIssueClosed || closed[1].Kind != activity.KindIncidentClosed {
		t.Fatalf("expected a closed issue and a closed incident, got %v", kindsOf(closed))
	}

	if closed[0].DedupKey != "issue:88:closed" || closed[1].DedupKey != "issue:88:closed:incident_closed" {
		t.Errorf("expected the incident keyed apart from its issue, got %q and %q", closed[0].DedupKey, closed[1].DedupKey)
	}

	if closed[1].ActorID != 10 || closed[1].ProjectID != 1 || !closed[1].OccurredAt.Equal(closed[0].OccurredAt) {
		t.Errorf("expected the incident credited like its issue, got %+v", closed[1])
	}

	for _, issueType := range []string{"Issue", "Task", ""} {
		if events := incident("close", issueType); len(events) != 1 {
			t.Errorf("type %q: expected only a closed issue, got %v", issueType, kindsOf(events))
		}
	}

	for _, action := range []string{"open", "reopen", "update"} {
		for _, event := range incident(action, "Incident") {
			if event.Kind == activity.KindIncidentClosed {
				t.Errorf("action %q: expected no closed incident", action)
			}
		}
	}
}

func TestNormalize_UnhandledPayloadYieldsNothing(t *testing.T) {
	t.Parallel()

	if events := normalize(&gitlab.ReleaseEvent{}, receivedAt); len(events) != 0 {
		t.Errorf("expected an event type this app tracks nothing for to yield nothing, got %v", kindsOf(events))
	}

	if events := normalize(nil, receivedAt); len(events) != 0 {
		t.Errorf("expected a nil payload to yield nothing, got %v", kindsOf(events))
	}
}

func TestParseEventTime_AcceptsGitLabsWebhookSpellings(t *testing.T) {
	t.Parallel()

	cases := map[string]time.Time{
		"2026-03-01 09:00:00 UTC":  time.Date(2026, time.March, 1, 9, 0, 0, 0, time.UTC),
		"2026-03-01T09:00:00Z":     time.Date(2026, time.March, 1, 9, 0, 0, 0, time.UTC),
		"2026-03-01T09:00:00.000Z": time.Date(2026, time.March, 1, 9, 0, 0, 0, time.UTC),
	}

	for raw, want := range cases {
		got := parseEventTime(raw, receivedAt)
		if !got.Equal(want) {
			t.Errorf("%q: expected %v, got %v", raw, want, got)
		}
	}
}

func TestParseEventTime_FallsBackRatherThanDroppingTheActivity(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{"", "not a timestamp"} {
		if got := parseEventTime(raw, receivedAt); !got.Equal(receivedAt) {
			t.Errorf("%q: expected the fallback %v, got %v", raw, receivedAt, got)
		}
	}
}

func TestParseEventTime_KeepsTheOffsetGitLabReported(t *testing.T) {
	t.Parallel()

	// The day and hour an activity falls on decide the day-based criteria,
	// so the instance's clock must not be shifted out from under them.
	got := parseEventTime("2026-03-01T23:30:00+02:00", receivedAt)

	if got.Hour() != 23 {
		t.Errorf("expected the reported hour 23 to survive, got %d", got.Hour())
	}
}
