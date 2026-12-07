package webhook

import (
	"context"
	"errors"
	"net/http"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
)

// fakeAuthorship answers a fixed count, or an error, and records the pushes
// it was asked about.
type fakeAuthorship struct {
	err      error
	asked    []eventsapi.Push
	authored int64
}

func (f *fakeAuthorship) Authored(_ context.Context, push *eventsapi.Push) (int64, error) {
	f.asked = append(f.asked, *push)

	return f.authored, f.err
}

const pushWithCommitsPayload = `{
  "object_kind": "push",
  "user_id": 10,
  "user_username": "alice",
  "project_id": 1,
  "ref": "refs/heads/main",
  "before": "aaaa",
  "after": "bbbb",
  "commits": [
    {"id": "c1", "author": {"name": "Alice", "email": "alice@example.com"}},
    {"id": "c2", "author": {"name": "Bob", "email": "bob@example.com"}}
  ],
  "total_commits_count": 2
}`

func TestReceiver_APushCreditsThePusherWithTheCommitsTheyAuthored(t *testing.T) {
	t.Parallel()

	queue := &fakeDispatcher{}
	counter := &fakeAuthorship{authored: 1}
	receiver := NewReceiver("s3cr3t", queue, WithAuthorship(counter))

	resp := deliver(t, receiver, "s3cr3t", "Push Hook", pushWithCommitsPayload)
	if resp.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.Code)
	}

	if len(counter.asked) != 1 {
		t.Fatalf("expected one authorship lookup, got %d", len(counter.asked))
	}

	asked := counter.asked[0]
	if asked.ProjectID != 1 || asked.PusherID != 10 || asked.Before != "aaaa" || asked.After != "bbbb" || asked.Total != 2 {
		t.Errorf("expected the push's project, pusher, SHAs and total, got %+v", asked)
	}

	if len(asked.AuthorEmails) != 2 || asked.AuthorEmails[0] != "alice@example.com" || asked.AuthorEmails[1] != "bob@example.com" {
		t.Errorf("expected the payload's author emails, got %v", asked.AuthorEmails)
	}

	commits := findKind(t, queue.accepted(), activity.KindCommit)
	if commits.Weight() != 1 || commits.ActorID != 10 || commits.DedupKey != "push:1:refs/heads/main:bbbb:commit" {
		t.Errorf("expected alice's one commit under the push's key, got %+v", commits)
	}
}

func TestReceiver_APushOfOnlyOtherPeoplesCommitsCreditsNone(t *testing.T) {
	t.Parallel()

	queue := &fakeDispatcher{}
	receiver := NewReceiver("s3cr3t", queue, WithAuthorship(&fakeAuthorship{authored: 0}))

	deliver(t, receiver, "s3cr3t", "Push Hook", pushWithCommitsPayload)

	for _, event := range queue.accepted() {
		if event.Kind == activity.KindCommit {
			t.Errorf("expected no commits credited, got %+v", event)
		}
	}
}

func TestReceiver_AFailedAuthorshipLookupCreditsNoCommits(t *testing.T) {
	t.Parallel()

	queue := &fakeDispatcher{}
	receiver := NewReceiver("s3cr3t", queue, WithAuthorship(&fakeAuthorship{authored: 2, err: errors.New("gitlab is down")}))

	resp := deliver(t, receiver, "s3cr3t", "Push Hook", pushWithCommitsPayload)
	if resp.Code != http.StatusOK {
		t.Fatalf("expected the push itself to be accepted, got %d", resp.Code)
	}

	if kinds := kindsOf(queue.accepted()); len(kinds) != 1 || kinds[0] != activity.KindPush {
		t.Errorf("expected the push alone, got %v", kinds)
	}
}

func TestReceiver_WithoutAuthorshipNoCommitsAreCredited(t *testing.T) {
	t.Parallel()

	queue := &fakeDispatcher{}
	receiver := NewReceiver("s3cr3t", queue)

	deliver(t, receiver, "s3cr3t", "Push Hook", pushWithCommitsPayload)

	if kinds := kindsOf(queue.accepted()); len(kinds) != 1 || kinds[0] != activity.KindPush {
		t.Errorf("expected the push alone, got %v", kinds)
	}
}

func TestDedupKeysAgree_AuthoredCommits(t *testing.T) {
	t.Parallel()

	counter := &fakeAuthorship{authored: 1}
	receiver := NewReceiver("s3cr3t", &fakeDispatcher{}, WithAuthorship(counter))

	for _, tc := range []struct {
		live  *gitlab.PushEvent
		event *gitlab.ProjectEvent
		name  string
	}{
		{
			name: "push",
			live: &gitlab.PushEvent{
				ProjectID: 7, UserID: 10, Ref: "refs/heads/main", Before: "aaaaaaa", After: "bbbbbbb", TotalCommitsCount: 3,
			},
			event: &gitlab.ProjectEvent{
				ID: 900, ProjectID: 7, AuthorID: 10, ActionName: "pushed to",
				PushData: gitlab.ProjectEventPushData{
					Action: "pushed", RefType: "branch", Ref: "main", CommitFrom: "aaaaaaa", CommitTo: "bbbbbbb", CommitCount: 3,
				},
			},
		},
		{
			name: "branch creation",
			live: &gitlab.PushEvent{
				ProjectID: 7, UserID: 10, Ref: "refs/heads/feature", Before: nullSHA, After: "bbbbbbb", TotalCommitsCount: 1,
			},
			event: &gitlab.ProjectEvent{
				ID: 901, ProjectID: 7, AuthorID: 10, ActionName: "pushed new",
				PushData: gitlab.ProjectEventPushData{Action: "created", RefType: "branch", Ref: "feature", CommitTo: "bbbbbbb", CommitCount: 1},
			},
		},
	} {
		live := receiver.authoredCommits(t.Context(), tc.live, receivedAt)

		historical, err := eventsapi.AuthoredCommits(t.Context(), counter, tc.event)
		if err != nil {
			t.Fatalf("%s: expected no error, got: %v", tc.name, err)
		}

		agreesOn(t, activity.KindCommit, live, historical)
	}
}
