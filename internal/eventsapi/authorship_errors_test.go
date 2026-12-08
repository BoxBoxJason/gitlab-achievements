package eventsapi

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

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

func TestAuthored_ARejectedRevisionCountsZero(t *testing.T) {
	t.Parallel()

	push := &Push{ProjectID: 1, PusherID: 10, Before: "aaaa", After: "bbbb", Total: 2}
	badRequest := &gitlab.ErrorResponse{StatusCode: http.StatusBadRequest}

	got, err := NewCounter(aliceEmails(), &fakeCommits{err: badRequest}).Authored(t.Context(), push)
	if err != nil || got != 0 {
		t.Errorf("expected 0 and no error, got %d, %v", got, err)
	}
}

func TestAuthored_AnUnauthorizedTokenIsReturned(t *testing.T) {
	t.Parallel()

	push := &Push{ProjectID: 1, PusherID: 10, Before: "aaaa", After: "bbbb", Total: 2}
	unauthorized := &gitlab.ErrorResponse{StatusCode: http.StatusUnauthorized}

	_, err := NewCounter(&fakeEmails{err: unauthorized}, &fakeCommits{}).Authored(t.Context(), push)
	if !errors.Is(err, unauthorized) {
		t.Errorf("expected the email lookup failure, got %v", err)
	}

	_, err = NewCounter(aliceEmails(), &fakeCommits{err: unauthorized}).Authored(t.Context(), push)
	if !errors.Is(err, unauthorized) {
		t.Errorf("expected the commit listing failure, got %v", err)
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
