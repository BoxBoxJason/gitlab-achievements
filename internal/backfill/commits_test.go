package backfill

import (
	"context"
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
)

func TestRun_LooksUpNoCommitsForExcludedPushers(t *testing.T) {
	t.Parallel()

	commits := &countingAuthorship{}
	processor := &recorder{}

	_, err := Run(t.Context(), oneProjectInstance(), testConn(t), processor, &Options{
		Commits: commits,
		Actors:  excludedUsers{10: true},
	})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if commits.calls != 0 {
		t.Errorf("expected no commit lookups for an excluded pusher, got %d", commits.calls)
	}

	for _, kind := range processor.kinds() {
		if kind == activity.KindCommit {
			t.Error("expected no commit activity for an excluded pusher")
		}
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
