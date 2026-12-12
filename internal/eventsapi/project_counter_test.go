package eventsapi

import (
	"errors"
	"fmt"
	"iter"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// fakeGraphSource serves a canned repository and counts its requests.
type fakeGraphSource struct {
	projectErr   error
	statistics   *gitlab.Statistics
	commits      []*gitlab.Commit
	listOpts     []gitlab.ListCommitsOptions
	projectCalls int
}

func (f *fakeGraphSource) ListCommits(_ any, opt *gitlab.ListCommitsOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Commit, error] {
	f.listOpts = append(f.listOpts, *opt)

	return func(yield func(*gitlab.Commit, error) bool) {
		for _, commit := range f.commits {
			if !yield(commit, nil) {
				return
			}
		}
	}
}

func (f *fakeGraphSource) GetProject(_ any, opt *gitlab.GetProjectOptions, _ ...gitlab.RequestOptionFunc) (*gitlab.Project, error) {
	f.projectCalls++

	if opt == nil || opt.Statistics == nil || !*opt.Statistics {
		return &gitlab.Project{}, nil
	}

	if f.projectErr != nil {
		return nil, f.projectErr
	}

	return &gitlab.Project{Statistics: f.statistics}, nil
}

// linearHistory is a branch of n commits c1..cn, all by alice.
func linearHistory(n int) []*gitlab.Commit {
	epoch := time.Date(2024, time.May, 1, 0, 0, 0, 0, time.UTC)
	commits := make([]*gitlab.Commit, 0, n)

	for i := 1; i <= n; i++ {
		committedAt := epoch.Add(time.Duration(i) * time.Minute)
		commit := &gitlab.Commit{ID: sha(i), AuthorEmail: "alice@example.com", CommittedDate: &committedAt}

		if i > 1 {
			commit.ParentIDs = []string{sha(i - 1)}
		}

		commits = append(commits, commit)
	}

	return commits
}

func sha(i int) string {
	return fmt.Sprintf("c%d", i)
}

// pushOf is a push of commits c(from+1)..c(to) by alice.
func pushOf(from, to int) *Push {
	return &Push{ProjectID: 1, PusherID: 10, Before: sha(from), After: sha(to), Total: int64(to - from)}
}

func TestProjectCounter_ListsTheGraphOnceItsCostIsReached(t *testing.T) {
	t.Parallel()

	// 150 commits on the default branch: 2 pages, so a budget of 4
	// requests.
	source := &fakeGraphSource{statistics: &gitlab.Statistics{CommitCount: 150}, commits: linearHistory(150)}
	commits := &fakeCommits{commits: authoredBy("alice@example.com")}
	counter := NewCounter(aliceEmails(), commits, WithCommitGraph(source)).ForProject(1, time.Time{})

	for i := range 10 {
		got, err := counter.Authored(t.Context(), pushOf(i*2+1, i*2+3))
		if err != nil {
			t.Fatalf("push %d: expected no error, got: %v", i, err)
		}

		if i >= 4 && got != 2 {
			t.Errorf("push %d: expected both commits credited from the graph, got %d", i, got)
		}
	}

	if len(commits.calls) != 4 {
		t.Errorf("expected 4 per-push requests before the graph, got %d: %v", len(commits.calls), commits.calls)
	}

	if len(source.listOpts) != 1 || source.listOpts[0].All == nil || !*source.listOpts[0].All {
		t.Errorf("expected one listing of every ref's commits, got %+v", source.listOpts)
	}

	if source.projectCalls != 1 {
		t.Errorf("expected the commit count read once, got %d", source.projectCalls)
	}
}

func TestProjectCounter_PassesTheLookBackFloorToTheListing(t *testing.T) {
	t.Parallel()

	source := &fakeGraphSource{statistics: &gitlab.Statistics{CommitCount: 50}, commits: linearHistory(20)}
	since := time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)
	counter := NewCounter(aliceEmails(), &fakeCommits{}, WithCommitGraph(source)).ForProject(1, since)

	for i := range 3 {
		if _, err := counter.Authored(t.Context(), pushOf(i+1, i+2)); err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
	}

	if len(source.listOpts) != 1 || source.listOpts[0].Since == nil || !source.listOpts[0].Since.Equal(since) {
		t.Errorf("expected the listing to start at the floor, got %+v", source.listOpts)
	}
}

func TestProjectCounter_FallsBackWhenTheGraphCannotAnswer(t *testing.T) {
	t.Parallel()

	source := &fakeGraphSource{statistics: &gitlab.Statistics{CommitCount: 50}, commits: linearHistory(20)}
	commits := &fakeCommits{}
	counter := NewCounter(aliceEmails(), commits, WithCommitGraph(source)).ForProject(1, time.Time{})

	for i := range 2 {
		if _, err := counter.Authored(t.Context(), pushOf(i+1, i+2)); err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
	}

	// The new head was force-pushed away and is not in the graph.
	if _, err := counter.Authored(t.Context(), &Push{ProjectID: 1, PusherID: 10, Before: sha(3), After: "gone", Total: 1}); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(commits.calls) != 3 || commits.calls[2] != "1 "+sha(3)+"..gone 1" {
		t.Errorf("expected the unanswerable push to be requested, got %v", commits.calls)
	}
}

func TestProjectCounter_KeepsPerPushRequestsWithoutACommitCount(t *testing.T) {
	t.Parallel()

	for name, source := range map[string]*fakeGraphSource{
		"no statistics": {commits: linearHistory(20)},
		"unreadable":    {statistics: &gitlab.Statistics{CommitCount: 10}, projectErr: errors.New("forbidden"), commits: linearHistory(20)},
	} {
		commits := &fakeCommits{}
		counter := NewCounter(aliceEmails(), commits, WithCommitGraph(source)).ForProject(1, time.Time{})

		for i := range 6 {
			if _, err := counter.Authored(t.Context(), pushOf(i+1, i+2)); err != nil {
				t.Fatalf("%s: expected no error, got: %v", name, err)
			}
		}

		if len(source.listOpts) != 0 || len(commits.calls) != 6 || source.projectCalls != 1 {
			t.Errorf("%s: expected 6 per-push requests, no listing and one count, got %d, %d and %d",
				name, len(commits.calls), len(source.listOpts), source.projectCalls)
		}
	}
}

func TestProjectCounter_AbandonsAGraphLargerThanEstimated(t *testing.T) {
	t.Parallel()

	// Estimated at 2 requests, i.e. at most 600 commits: 700 is too many.
	source := &fakeGraphSource{statistics: &gitlab.Statistics{CommitCount: 1}, commits: linearHistory(700)}
	commits := &fakeCommits{}
	counter := NewCounter(aliceEmails(), commits, WithCommitGraph(source)).ForProject(1, time.Time{})

	for i := range 5 {
		if _, err := counter.Authored(t.Context(), pushOf(i+1, i+2)); err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
	}

	if len(source.listOpts) != 1 || len(commits.calls) != 5 {
		t.Errorf("expected one abandoned listing and 5 per-push requests, got %d and %d", len(source.listOpts), len(commits.calls))
	}
}

func TestProjectCounter_LeavesOtherProjectsToTheCounter(t *testing.T) {
	t.Parallel()

	source := &fakeGraphSource{statistics: &gitlab.Statistics{CommitCount: 10}, commits: linearHistory(20)}
	commits := &fakeCommits{}
	counter := NewCounter(aliceEmails(), commits, WithCommitGraph(source)).ForProject(1, time.Time{})

	for range 4 {
		push := pushOf(1, 2)
		push.ProjectID = 2

		if _, err := counter.Authored(t.Context(), push); err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
	}

	if len(source.listOpts) != 0 || source.projectCalls != 0 || len(commits.calls) != 4 {
		t.Errorf("expected another project's pushes to be requested one by one, got %v", commits.calls)
	}
}

func TestForProject_ReturnsTheCounterWithoutACommitGraph(t *testing.T) {
	t.Parallel()

	counter := NewCounter(aliceEmails(), &fakeCommits{})

	if got := ForProject(counter, 1, time.Time{}); got != counter {
		t.Errorf("expected the counter itself, got %T", got)
	}

	if got := ForProject(nil, 1, time.Time{}); got != nil {
		t.Errorf("expected nil to stay nil, got %T", got)
	}
}
