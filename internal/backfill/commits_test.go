package backfill

import (
	"context"
	"errors"
	"testing"
	"time"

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

// scopedAuthorship records the projects it is narrowed to, crediting every
// commit through the narrowed counter.
type scopedAuthorship struct {
	since    time.Time
	scopes   []int64
	narrowed countingAuthorship
}

func (*scopedAuthorship) Authored(_ context.Context, _ *eventsapi.Push) (int64, error) {
	return 0, errors.New("expected the project-scoped counter to be used")
}

func (s *scopedAuthorship) ForProject(projectID int64, since time.Time) eventsapi.CommitAuthorship {
	s.scopes = append(s.scopes, projectID)
	s.since = since

	return &s.narrowed
}

func TestRun_CountsEachProjectsCommitsThroughACounterScopedToIt(t *testing.T) {
	t.Parallel()

	read := oneProjectInstance()
	read.projects = append(read.projects, groupProject(2))
	commits := &scopedAuthorship{}
	since := time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)

	_, err := Run(t.Context(), read, testConn(t), &recorder{}, &Options{Commits: commits, Since: since})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(commits.scopes) != 2 || commits.scopes[0] != 1 || commits.scopes[1] != 2 || !commits.since.Equal(since) {
		t.Errorf("expected projects 1 and 2 scoped from %s, got %v from %s", since, commits.scopes, commits.since)
	}

	if commits.narrowed.calls != 1 {
		t.Errorf("expected the push to be counted by the scoped counter, got %d calls", commits.narrowed.calls)
	}
}
