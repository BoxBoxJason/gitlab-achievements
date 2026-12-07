package reconcile

import (
	"context"
	"errors"
	"testing"
	"time"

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
