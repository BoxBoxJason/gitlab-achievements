package reconcile

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
)

func TestRun_FailsWhenCommitAuthorshipCannotBeRead(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	_, err := Run(t.Context(), oneProjectInstance(), conn, &recorder{}, Options{
		Lookback: testLookback,
		Now:      func() time.Time { return startedAt },
		Commits:  failingAuthorship{},
	})
	if err == nil {
		t.Fatal("expected an unreadable push to fail the pass")
	}

	if _, found, completedErr := CompletedAt(conn); completedErr != nil || found {
		t.Error("expected no watermark after a pass whose commits were never counted")
	}
}

// failingAuthorship fails every lookup.
type failingAuthorship struct{}

func (failingAuthorship) Authored(context.Context, *eventsapi.Push) (int64, error) {
	return 0, errors.New("gitlab is down")
}

func TestRun_LooksUpNoCommitsForExcludedPushers(t *testing.T) {
	t.Parallel()

	commits := &countingAuthorship{}
	processed := &recorder{}

	_, err := Run(t.Context(), oneProjectInstance(), testConn(t), processed, Options{
		Lookback: testLookback,
		Now:      func() time.Time { return startedAt },
		Commits:  commits,
		Actors:   excludedUsers{10: true},
	})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if commits.calls != 0 {
		t.Errorf("expected no commit lookups for an excluded pusher, got %d", commits.calls)
	}

	if hasKind(processed.events, activity.KindCommit) {
		t.Error("expected no commit activity for an excluded pusher")
	}
}

func TestRun_SkipsEventsBeforeTheWindow(t *testing.T) {
	t.Parallel()

	read := oneProjectInstance()
	read.events[1][0].CreatedAt = startedAt.Add(-testLookback - time.Hour).Format(time.RFC3339)

	commits := &countingAuthorship{}
	processed := &recorder{}

	report, err := Run(t.Context(), read, testConn(t), processed, Options{
		Lookback: testLookback,
		Now:      func() time.Time { return startedAt },
		Commits:  commits,
	})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if commits.calls != 0 || report.Events != 0 {
		t.Errorf("expected an event before the window to be skipped, got %d lookups and %d events", commits.calls, report.Events)
	}
}

func TestRun_KeepsEventsWhoseDateGitLabDidNotReport(t *testing.T) {
	t.Parallel()

	read := oneProjectInstance()
	read.events[1][0].CreatedAt = ""

	report, err := Run(t.Context(), read, testConn(t), &recorder{}, Options{
		Lookback: testLookback,
		Now:      func() time.Time { return startedAt },
		Commits:  &countingAuthorship{},
	})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Events != 1 {
		t.Errorf("expected the undated event to be processed, got %d events", report.Events)
	}
}

// countingAuthorship credits every commit and counts lookups.
type countingAuthorship struct {
	calls int
}

func (c *countingAuthorship) Authored(_ context.Context, push *eventsapi.Push) (int64, error) {
	c.calls++

	return push.Total, nil
}

// excludedUsers excludes the GitLab users it holds.
type excludedUsers map[int64]bool

func (e excludedUsers) Excludes(_ context.Context, gitlabUserID int64, _ string) (bool, error) {
	return e[gitlabUserID], nil
}

func hasKind(events []activity.Event, kind activity.Kind) bool {
	for i := range events {
		if events[i].Kind == kind {
			return true
		}
	}

	return false
}
