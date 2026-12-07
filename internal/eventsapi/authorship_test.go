package eventsapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// fakeEmails serves canned emails per user and counts lookups.
type fakeEmails struct {
	err     error
	emails  map[int64][]string
	lookups int
}

func (f *fakeEmails) UserEmails(_ context.Context, userID int64) ([]string, error) {
	f.lookups++

	return f.emails[userID], f.err
}

// fakeCommits serves canned commits and records the requests made.
type fakeCommits struct {
	err     error
	commits []*gitlab.Commit
	calls   []string
}

func (f *fakeCommits) NewestCommits(pid any, revision string, limit int64, _ ...gitlab.RequestOptionFunc) ([]*gitlab.Commit, error) {
	f.calls = append(f.calls, fmt.Sprintf("%v %s %d", pid, revision, limit))

	return f.commits, f.err
}

func authoredBy(emails ...string) []*gitlab.Commit {
	commits := make([]*gitlab.Commit, 0, len(emails))
	for _, email := range emails {
		commits = append(commits, &gitlab.Commit{AuthorEmail: email})
	}

	return commits
}

func aliceEmails() *fakeEmails {
	return &fakeEmails{emails: map[int64][]string{10: {"alice@example.com", "", "Alice@Work.example"}}}
}

func TestAuthored_CountsOnlyThePushersCommits(t *testing.T) {
	t.Parallel()

	commits := &fakeCommits{}
	counter := NewCounter(aliceEmails(), commits)

	got, err := counter.Authored(t.Context(), &Push{
		ProjectID: 1, PusherID: 10, Before: "aaaa", After: "bbbb", Total: 3,
		AuthorEmails: []string{"alice@example.com", "bob@example.com", " ALICE@work.example "},
	})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if got != 2 {
		t.Errorf("expected alice's 2 commits, got %d", got)
	}

	if len(commits.calls) != 0 {
		t.Errorf("expected a complete commit list to need no request, got %v", commits.calls)
	}
}

func TestAuthored_AMirrorSyncOfOtherPeoplesCommitsCountsNothing(t *testing.T) {
	t.Parallel()

	counter := NewCounter(aliceEmails(), &fakeCommits{})

	got, err := counter.Authored(t.Context(), &Push{
		ProjectID: 1, PusherID: 10, Before: "aaaa", After: "bbbb", Total: 2,
		AuthorEmails: []string{"upstream-dev@example.org", "12345+someone@users.noreply.github.com"},
	})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if got != 0 {
		t.Errorf("expected no commits credited to the mirror's owner, got %d", got)
	}
}

func TestAuthored_ListsTheRangeWhenThePushListIsIncomplete(t *testing.T) {
	t.Parallel()

	commits := &fakeCommits{commits: authoredBy("alice@example.com", "bob@example.com", "alice@example.com")}
	counter := NewCounter(aliceEmails(), commits)

	got, err := counter.Authored(t.Context(), &Push{
		ProjectID: 1, PusherID: 10, Before: "aaaa", After: "bbbb", Total: 3,
		AuthorEmails: []string{"alice@example.com"},
	})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if got != 2 {
		t.Errorf("expected 2 commits, got %d", got)
	}

	if len(commits.calls) != 1 || commits.calls[0] != "1 aaaa..bbbb 3" {
		t.Errorf("expected one request for the before..after range, got %v", commits.calls)
	}
}

func TestAuthored_ANewRefListsItsNewestCommits(t *testing.T) {
	t.Parallel()

	for _, before := range []string{"", nullSHA} {
		commits := &fakeCommits{commits: authoredBy("alice@example.com")}
		counter := NewCounter(aliceEmails(), commits)

		got, err := counter.Authored(t.Context(), &Push{ProjectID: 1, PusherID: 10, Before: before, After: "bbbb", Total: 4})
		if err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}

		if got != 1 {
			t.Errorf("before %q: expected 1 commit, got %d", before, got)
		}

		if len(commits.calls) != 1 || commits.calls[0] != "1 bbbb 4" {
			t.Errorf("before %q: expected one request for the 4 newest commits of after, got %v", before, commits.calls)
		}
	}
}

func TestAuthored_AHugePushCostsOneBoundedRequest(t *testing.T) {
	t.Parallel()

	commits := &fakeCommits{commits: authoredBy("upstream@example.org")}
	counter := NewCounter(aliceEmails(), commits)

	_, err := counter.Authored(t.Context(), &Push{ProjectID: 1, PusherID: 10, Before: "aaaa", After: "bbbb", Total: 250_000})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(commits.calls) != 1 || commits.calls[0] != fmt.Sprintf("1 aaaa..bbbb %d", maxInspectedCommits) {
		t.Errorf("expected a single request for %d commits, got %v", maxInspectedCommits, commits.calls)
	}
}

func TestAuthored_NeverExceedsThePushTotal(t *testing.T) {
	t.Parallel()

	commits := &fakeCommits{commits: authoredBy("alice@example.com", "alice@example.com", "alice@example.com")}
	counter := NewCounter(aliceEmails(), commits)

	got, err := counter.Authored(t.Context(), &Push{ProjectID: 1, PusherID: 10, Before: "aaaa", After: "bbbb", Total: 2})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if got != 2 {
		t.Errorf("expected the count capped at the push's 2 commits, got %d", got)
	}
}

func TestAuthored_NothingToCountMakesNoRequests(t *testing.T) {
	t.Parallel()

	emails := aliceEmails()
	commits := &fakeCommits{}
	counter := NewCounter(emails, commits)

	for _, push := range []*Push{
		{ProjectID: 1, PusherID: 10, Before: "aaaa", After: "bbbb", Total: 0},
		{ProjectID: 1, PusherID: 10, Before: "aaaa", After: nullSHA, Total: 2},
		{ProjectID: 1, PusherID: 10, Before: "aaaa", After: "", Total: 2},
	} {
		got, err := counter.Authored(t.Context(), push)
		if err != nil || got != 0 {
			t.Errorf("%+v: expected 0 and no error, got %d, %v", push, got, err)
		}
	}

	if emails.lookups != 0 || len(commits.calls) != 0 {
		t.Errorf("expected no requests, got %d email lookups and %v", emails.lookups, commits.calls)
	}
}

func TestAuthored_WhatGitLabNoLongerHasCountsZero(t *testing.T) {
	t.Parallel()

	push := &Push{ProjectID: 1, PusherID: 10, Before: "aaaa", After: "bbbb", Total: 2}
	notFound := fmt.Errorf("wrapped: %w", gitlab.ErrNotFound)

	got, err := NewCounter(&fakeEmails{err: notFound}, &fakeCommits{}).Authored(t.Context(), push)
	if err != nil || got != 0 {
		t.Errorf("deleted pusher: expected 0 and no error, got %d, %v", got, err)
	}

	got, err = NewCounter(aliceEmails(), &fakeCommits{err: notFound}).Authored(t.Context(), push)
	if err != nil || got != 0 {
		t.Errorf("vanished commits: expected 0 and no error, got %d, %v", got, err)
	}
}

func TestAuthored_OtherFailuresAreReturned(t *testing.T) {
	t.Parallel()

	push := &Push{ProjectID: 1, PusherID: 10, Before: "aaaa", After: "bbbb", Total: 2}
	unavailable := &gitlab.ErrorResponse{StatusCode: http.StatusServiceUnavailable}

	_, err := NewCounter(&fakeEmails{err: unavailable}, &fakeCommits{}).Authored(t.Context(), push)
	if !errors.Is(err, unavailable) {
		t.Errorf("expected the email lookup failure, got %v", err)
	}

	_, err = NewCounter(aliceEmails(), &fakeCommits{err: unavailable}).Authored(t.Context(), push)
	if !errors.Is(err, unavailable) {
		t.Errorf("expected the commit listing failure, got %v", err)
	}
}

func TestAuthored_UnpermittedLookupsCreditWhatCanBeRead(t *testing.T) {
	t.Parallel()

	push := &Push{ProjectID: 1, PusherID: 10, Before: "aaaa", After: "bbbb", Total: 2}
	forbidden := &gitlab.ErrorResponse{StatusCode: http.StatusForbidden}

	partial := &fakeEmails{err: forbidden, emails: map[int64][]string{10: {"alice@example.com"}}}
	commits := &fakeCommits{commits: authoredBy("alice@example.com", "alice@work.example")}

	got, err := NewCounter(partial, commits).Authored(t.Context(), push)
	if err != nil || got != 1 {
		t.Errorf("unlisted secondary emails: expected 1 and no error, got %d, %v", got, err)
	}

	got, err = NewCounter(aliceEmails(), &fakeCommits{err: forbidden}).Authored(t.Context(), push)
	if err != nil || got != 0 {
		t.Errorf("unlisted commits: expected 0 and no error, got %d, %v", got, err)
	}
}

func TestAuthored_CachesUnpermittedEmailLookups(t *testing.T) {
	t.Parallel()

	emails := &fakeEmails{err: &gitlab.ErrorResponse{StatusCode: http.StatusForbidden}}
	counter := NewCounter(emails, &fakeCommits{})
	push := &Push{ProjectID: 1, PusherID: 10, Before: "aaaa", After: "bbbb", Total: 1}

	for range 3 {
		if _, err := counter.Authored(t.Context(), push); err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
	}

	if emails.lookups != 1 {
		t.Errorf("expected one email lookup for three pushes, got %d", emails.lookups)
	}
}

func TestAuthored_CachesThePushersEmails(t *testing.T) {
	t.Parallel()

	emails := aliceEmails()
	counter := NewCounter(emails, &fakeCommits{})

	now := time.Date(2026, time.March, 4, 12, 0, 0, 0, time.UTC)
	counter.now = func() time.Time { return now }

	push := &Push{
		ProjectID: 1, PusherID: 10, Before: "aaaa", After: "bbbb", Total: 1,
		AuthorEmails: []string{"alice@example.com"},
	}

	for range 3 {
		if _, err := counter.Authored(t.Context(), push); err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
	}

	if emails.lookups != 1 {
		t.Errorf("expected one email lookup for three pushes, got %d", emails.lookups)
	}

	now = now.Add(emailTTL)

	if _, err := counter.Authored(t.Context(), push); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if emails.lookups != 2 {
		t.Errorf("expected the emails read again once the cache expired, got %d lookups", emails.lookups)
	}
}
