package webhook

import (
	"slices"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
)

// The tests in this file check that the webhook normalizer and the eventsapi
// normalizer derive identical dedup keys for the same activity. Where the
// Events API cannot describe an activity, it must produce nothing.

// agreesOn asserts that both producers derive the same key for the kind of
// activity a case is about.
func agreesOn(t *testing.T, kind activity.Kind, live, historical []activity.Event) {
	t.Helper()

	liveEvent := findKind(t, live, kind)
	historicalEvent := findKind(t, historical, kind)

	if liveEvent.DedupKey != historicalEvent.DedupKey {
		t.Errorf("%s would be counted twice: the live path keys it %q, the events api %q",
			kind, liveEvent.DedupKey, historicalEvent.DedupKey)
	}
}

func TestDedupKeysAgree_Push(t *testing.T) {
	t.Parallel()

	live := normalize(&gitlab.PushEvent{
		ProjectID: 7, UserID: 10, UserUsername: "alice",
		Ref:               "refs/heads/main",
		Before:            "aaaaaaa",
		After:             "bbbbbbb",
		TotalCommitsCount: 3,
	}, receivedAt)

	historical := eventsapi.NormalizeProjectEvent(&gitlab.ProjectEvent{
		ID: 900, ProjectID: 7, AuthorID: 10, AuthorUsername: "alice",
		ActionName: "pushed to",
		PushData: gitlab.ProjectEventPushData{
			Action: "pushed", RefType: "branch", Ref: "main",
			CommitFrom: "aaaaaaa", CommitTo: "bbbbbbb", CommitCount: 3,
		},
	})

	agreesOn(t, activity.KindPush, live, historical)
	agreesOn(t, activity.KindCommit, live, historical)
}

func TestDedupKeysAgree_BranchCreation(t *testing.T) {
	t.Parallel()

	live := normalize(&gitlab.PushEvent{
		ProjectID: 7, UserID: 10,
		Ref:               "refs/heads/feature",
		Before:            nullSHA,
		After:             "bbbbbbb",
		TotalCommitsCount: 1,
	}, receivedAt)

	historical := eventsapi.NormalizeProjectEvent(&gitlab.ProjectEvent{
		ID: 901, ProjectID: 7, AuthorID: 10, ActionName: "pushed new",
		PushData: gitlab.ProjectEventPushData{
			Action: "created", RefType: "branch", Ref: "feature",
			CommitTo: "bbbbbbb", CommitCount: 1,
		},
	})

	agreesOn(t, activity.KindPush, live, historical)
	agreesOn(t, activity.KindBranchCreated, live, historical)
	agreesOn(t, activity.KindCommit, live, historical)
}

// A ref deletion is where the two payloads describe the same thing most
// differently: a webhook reports the null SHA as the push's "after", and an
// event reports no commit_to at all.
func TestDedupKeysAgree_BranchDeletion(t *testing.T) {
	t.Parallel()

	live := normalize(&gitlab.PushEvent{
		ProjectID: 7, UserID: 10,
		Ref:    "refs/heads/stale",
		Before: "aaaaaaa",
		After:  nullSHA,
	}, receivedAt)

	historical := eventsapi.NormalizeProjectEvent(&gitlab.ProjectEvent{
		ID: 902, ProjectID: 7, AuthorID: 10, ActionName: "deleted",
		PushData: gitlab.ProjectEventPushData{
			Action: "removed", RefType: "branch", Ref: "stale", CommitFrom: "aaaaaaa",
		},
	})

	agreesOn(t, activity.KindPush, live, historical)
}

func TestDedupKeysAgree_TagPush(t *testing.T) {
	t.Parallel()

	live := normalize(&gitlab.TagEvent{
		ProjectID: 7, UserID: 10,
		Ref:    "refs/tags/v1.0.0",
		Before: nullSHA,
		After:  "bbbbbbb",
	}, receivedAt)

	historical := eventsapi.NormalizeProjectEvent(&gitlab.ProjectEvent{
		ID: 903, ProjectID: 7, AuthorID: 10, ActionName: "pushed new",
		PushData: gitlab.ProjectEventPushData{
			Action: "created", RefType: "tag", Ref: "v1.0.0", CommitTo: "bbbbbbb",
		},
	})

	agreesOn(t, activity.KindPush, live, historical)
	agreesOn(t, activity.KindTagCreated, live, historical)
}

// TestDedupKeysAgree_TagPushCountsNoCommitsOnEitherPath checks that neither
// path counts the commits of a tag push.
func TestDedupKeysAgree_TagPushCountsNoCommitsOnEitherPath(t *testing.T) {
	t.Parallel()

	live := normalize(&gitlab.TagEvent{
		ProjectID: 7, UserID: 10, Ref: "refs/tags/v1.0.0", Before: nullSHA, After: "bbbbbbb",
	}, receivedAt)

	historical := eventsapi.NormalizeProjectEvent(&gitlab.ProjectEvent{
		ID: 904, ProjectID: 7, AuthorID: 10, ActionName: "pushed new",
		PushData: gitlab.ProjectEventPushData{
			Action: "created", RefType: "tag", Ref: "v1.0.0",
			CommitTo: "bbbbbbb", CommitCount: 40,
		},
	})

	for _, event := range slices.Concat(live, historical) {
		if event.Kind == activity.KindCommit {
			t.Errorf("expected a tag push to count no commits, got %q", event.DedupKey)
		}
	}
}

func TestDedupKeysAgree_MergeRequestActions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		liveAction string
		eventName  string
		kind       activity.Kind
	}{
		{"opened", "open", "opened", activity.KindMergeRequestOpened},
		{"merged, which the events api calls accepted", "merge", "accepted", activity.KindMergeRequestMerged},
		{"closed", "close", "closed", activity.KindMergeRequestClosed},
		{"approved", "approval", "approved", activity.KindMergeRequestApproved},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			live := normalize(&gitlab.MergeEvent{
				User: &gitlab.EventUser{ID: 10, Username: "alice"},
				ObjectAttributes: gitlab.MergeEventObjectAttributes{
					ID: 3300, TargetProjectID: 7, Action: tc.liveAction,
				},
			}, receivedAt)

			historical := eventsapi.NormalizeProjectEvent(&gitlab.ProjectEvent{
				ID: 905, ProjectID: 7, AuthorID: 10, AuthorUsername: "alice",
				TargetType: "MergeRequest", TargetID: 3300, ActionName: tc.eventName,
			})

			agreesOn(t, tc.kind, live, historical)
		})
	}
}

// An approval is keyed per approver on both paths, so the second reviewer
// on a merge request is counted and neither reviewer's approval collapses
// into the other's.
func TestDedupKeysAgree_ApprovalIsScopedToTheApprover(t *testing.T) {
	t.Parallel()

	live := normalize(&gitlab.MergeEvent{
		User:             &gitlab.EventUser{ID: 11, Username: "bob"},
		ObjectAttributes: gitlab.MergeEventObjectAttributes{ID: 3300, Action: "approval"},
	}, receivedAt)

	historical := eventsapi.NormalizeProjectEvent(&gitlab.ProjectEvent{
		ID: 906, AuthorID: 11, TargetType: "MergeRequest", TargetID: 3300, ActionName: "approved",
	})

	agreesOn(t, activity.KindMergeRequestApproved, live, historical)

	other := eventsapi.NormalizeProjectEvent(&gitlab.ProjectEvent{
		ID: 907, AuthorID: 12, TargetType: "MergeRequest", TargetID: 3300, ActionName: "approved",
	})

	if historical[0].DedupKey == other[0].DedupKey {
		t.Errorf("expected two approvers of one merge request to be counted separately, both keyed %q",
			historical[0].DedupKey)
	}
}

func TestDedupKeysAgree_IssueActions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		liveAction string
		eventName  string
		targetType string
		kind       activity.Kind
	}{
		{"open", "opened", "Issue", activity.KindIssueOpened},
		{"close", "closed", "Issue", activity.KindIssueClosed},
		// Newer instances report an issue as a work item; the identifier
		// behind it is the same, so the key has to be too.
		{"open", "opened", "WorkItem", activity.KindIssueOpened},
	}

	for _, tc := range tests {
		t.Run(tc.targetType+" "+tc.liveAction, func(t *testing.T) {
			t.Parallel()

			live := normalize(&gitlab.IssueEvent{
				User: &gitlab.EventUser{ID: 10, Username: "alice"},
				ObjectAttributes: gitlab.IssueEventObjectAttributes{
					ID: 4400, ProjectID: 7, Action: tc.liveAction,
				},
			}, receivedAt)

			historical := eventsapi.NormalizeProjectEvent(&gitlab.ProjectEvent{
				ID: 908, ProjectID: 7, AuthorID: 10,
				TargetType: tc.targetType, TargetID: 4400, ActionName: tc.eventName,
			})

			agreesOn(t, tc.kind, live, historical)
		})
	}
}

func TestDedupKeysAgree_Comment(t *testing.T) {
	t.Parallel()

	live := normalize(&gitlab.IssueCommentEvent{
		User: &gitlab.User{ID: 10, Username: "alice"},
		ObjectAttributes: gitlab.IssueCommentEventObjectAttributes{
			ID: 5500, AuthorID: 10, ProjectID: 7, CreatedAt: "2026-03-04 11:00:00 UTC",
		},
	}, receivedAt)

	historical := eventsapi.NormalizeProjectEvent(&gitlab.ProjectEvent{
		ID: 909, ProjectID: 7, AuthorID: 10, AuthorUsername: "alice",
		TargetType: "Note", TargetID: 5500, ActionName: "commented on",
		Note: gitlab.ProjectEventNote{ID: 5500},
	})

	agreesOn(t, activity.KindComment, live, historical)
}
