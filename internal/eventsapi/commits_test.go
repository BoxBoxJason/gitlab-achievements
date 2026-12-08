package eventsapi

import (
	"context"
	"errors"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// fakeAuthorship answers a fixed count, or an error, and records the pushes
// it was asked about.
type fakeAuthorship struct {
	err      error
	asked    []Push
	authored int64
}

func (f *fakeAuthorship) Authored(_ context.Context, push *Push) (int64, error) {
	f.asked = append(f.asked, *push)

	return f.authored, f.err
}

func branchPush() *gitlab.ProjectEvent {
	return &gitlab.ProjectEvent{
		ID: 1, ProjectID: 7, AuthorID: 10, AuthorUsername: "alice", ActionName: "pushed to",
		CreatedAt: "2026-03-04T12:00:00Z",
		PushData: gitlab.ProjectEventPushData{
			Action: "pushed", RefType: "branch", Ref: "main", CommitFrom: "aaaa", CommitTo: "bbbb", CommitCount: 5,
		},
	}
}

func TestAuthoredCommits_CreditsThePushersOwnCommits(t *testing.T) {
	t.Parallel()

	counter := &fakeAuthorship{authored: 2}

	got, err := AuthoredCommits(t.Context(), counter, branchPush())
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(counter.asked) != 1 {
		t.Fatalf("expected one authorship lookup, got %d", len(counter.asked))
	}

	asked := counter.asked[0]
	if asked.ProjectID != 7 || asked.PusherID != 10 || asked.Before != "aaaa" || asked.After != "bbbb" ||
		asked.Total != 5 || asked.AuthorEmails != nil {
		t.Errorf("expected the push's project, author, SHAs and total, got %+v", asked)
	}

	if len(got) != 1 {
		t.Fatalf("expected one commit activity, got %v", kindsOf(got))
	}

	commits := got[0]
	if commits.Kind != activity.KindCommit || commits.Weight() != 2 || commits.ActorID != 10 || commits.ActorUsername != "alice" {
		t.Errorf("expected alice's 2 commits, got %+v", commits)
	}

	if commits.DedupKey != "push:7:refs/heads/main:bbbb:commit" {
		t.Errorf("expected the push's key, got %q", commits.DedupKey)
	}

	if commits.OccurredAt.IsZero() {
		t.Error("expected the event's date to be carried")
	}
}

func TestAuthoredCommits_YieldsNothingWhenThereIsNothingToCredit(t *testing.T) {
	t.Parallel()

	tag := branchPush()
	tag.PushData.RefType = "tag"

	empty := branchPush()
	empty.PushData.CommitCount = 0

	anonymous := branchPush()
	anonymous.AuthorID = 0

	notPush := &gitlab.ProjectEvent{ID: 2, AuthorID: 10, ActionName: "opened", TargetType: "Issue"}

	for name, event := range map[string]*gitlab.ProjectEvent{
		"tag push": tag, "no commits": empty, "no author": anonymous, "not a push": notPush, "nil event": nil,
	} {
		counter := &fakeAuthorship{authored: 3}

		got, err := AuthoredCommits(t.Context(), counter, event)
		if err != nil || len(got) != 0 || len(counter.asked) != 0 {
			t.Errorf("%s: expected nothing and no lookup, got %v, %v after %d lookups", name, kindsOf(got), err, len(counter.asked))
		}
	}

	got, err := AuthoredCommits(t.Context(), nil, branchPush())
	if err != nil || len(got) != 0 {
		t.Errorf("nil counter: expected nothing, got %v, %v", kindsOf(got), err)
	}

	got, err = AuthoredCommits(t.Context(), &fakeAuthorship{authored: 0}, branchPush())
	if err != nil || len(got) != 0 {
		t.Errorf("none authored: expected nothing, got %v, %v", kindsOf(got), err)
	}
}

func TestAuthoredCommits_ReturnsLookupFailures(t *testing.T) {
	t.Parallel()

	failure := errors.New("gitlab is down")

	_, err := AuthoredCommits(t.Context(), &fakeAuthorship{err: failure}, branchPush())
	if !errors.Is(err, failure) {
		t.Errorf("expected the lookup failure, got %v", err)
	}
}
