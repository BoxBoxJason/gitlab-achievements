package eventsapi

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// node is one commit of a test graph: its SHA, parents, and minutes after
// the epoch it was committed at. Its author email is "<sha>@example.com".
type node struct {
	sha     string
	parents []string
	minute  int
}

// testGraph builds a commitGraph from nodes.
func testGraph(nodes ...node) *commitGraph {
	epoch := time.Date(2024, time.May, 1, 0, 0, 0, 0, time.UTC)
	graph := &commitGraph{commits: map[string]*graphCommit{}}

	for _, n := range nodes {
		graph.commits[n.sha] = &graphCommit{
			committedAt: epoch.Add(time.Duration(n.minute) * time.Minute),
			authorEmail: n.sha + "@example.com",
			parents:     n.parents,
		}
	}

	graph.computeGenerations()

	return graph
}

// shas strips the email domain the test graph adds, sorted.
func shas(emails []string) []string {
	out := make([]string, 0, len(emails))
	for _, email := range emails {
		out = append(out, email[:len(email)-len("@example.com")])
	}

	slices.Sort(out)

	return out
}

// mergedFeature is main A-B-M, where M merges feature A-F1-F2.
func mergedFeature() *commitGraph {
	return testGraph(
		node{sha: "A", minute: 0},
		node{sha: "B", parents: []string{"A"}, minute: 2},
		node{sha: "F1", parents: []string{"A"}, minute: 1},
		node{sha: "F2", parents: []string{"F1"}, minute: 3},
		node{sha: "M", parents: []string{"B", "F2"}, minute: 4},
	)
}

func TestComputeGenerations_OrdersEveryCommitAfterItsParents(t *testing.T) {
	t.Parallel()

	graph := mergedFeature()

	for sha, commit := range graph.commits {
		for _, parent := range commit.parents {
			if commit.generation <= graph.commits[parent].generation {
				t.Errorf("%s (generation %d) is not after its parent %s (generation %d)", sha, commit.generation, parent, graph.commits[parent].generation)
			}
		}
	}
}

func TestRangeEmails_FastForward(t *testing.T) {
	t.Parallel()

	graph := testGraph(
		node{sha: "A", minute: 0},
		node{sha: "B", parents: []string{"A"}, minute: 1},
		node{sha: "C", parents: []string{"B"}, minute: 2},
		node{sha: "D", parents: []string{"C"}, minute: 3},
	)

	got, ok := graph.rangeEmails("B", "D", 100)
	if !ok || !slices.Equal(shas(got), []string{"C", "D"}) {
		t.Errorf("expected C and D, got %v (%v)", got, ok)
	}
}

func TestRangeEmails_MergeBringsInTheFeatureButNotTheMergeBase(t *testing.T) {
	t.Parallel()

	got, ok := mergedFeature().rangeEmails("B", "M", 100)
	if !ok || !slices.Equal(shas(got), []string{"F1", "F2", "M"}) {
		t.Errorf("expected F1, F2 and M, got %v (%v)", got, ok)
	}
}

func TestRangeEmails_ForcePushCountsOnlyWhatTheOldHeadLacked(t *testing.T) {
	t.Parallel()

	// The branch moved from F2 to B: only B is new to it.
	got, ok := mergedFeature().rangeEmails("F2", "B", 100)
	if !ok || !slices.Equal(shas(got), []string{"B"}) {
		t.Errorf("expected B, got %v (%v)", got, ok)
	}
}

func TestRangeEmails_EmptyRanges(t *testing.T) {
	t.Parallel()

	graph := mergedFeature()

	for _, pair := range [][2]string{{"M", "M"}, {"M", "B"}} {
		got, ok := graph.rangeEmails(pair[0], pair[1], 100)
		if !ok || len(got) != 0 {
			t.Errorf("%s..%s: expected an empty range, got %v (%v)", pair[0], pair[1], got, ok)
		}
	}
}

func TestRangeEmails_RefusesARangeLargerThanTheLimit(t *testing.T) {
	t.Parallel()

	if got, ok := mergedFeature().rangeEmails("B", "M", 2); ok {
		t.Errorf("expected no answer for 3 commits over a limit of 2, got %v", got)
	}
}

func TestRangeEmails_RefusesCommitsTheGraphLacks(t *testing.T) {
	t.Parallel()

	graph := testGraph(
		node{sha: "B", parents: []string{"A"}, minute: 1},
		node{sha: "C", parents: []string{"B"}, minute: 2},
	)

	for _, pair := range [][2]string{{"gone", "C"}, {"C", "gone"}, {"X", "C"}} {
		if got, ok := graph.rangeEmails(pair[0], pair[1], 100); ok {
			t.Errorf("%s..%s: expected no answer, got %v", pair[0], pair[1], got)
		}
	}

	// B's parent was cut off: whether it is in the range is unknown.
	graph.commits["X"] = &graphCommit{parents: []string{"A"}}
	graph.computeGenerations()

	if got, ok := graph.rangeEmails("X", "C", 100); ok {
		t.Errorf("expected no answer past a missing parent, got %v", got)
	}
}

// ancestors returns sha and every commit reachable from it.
func ancestors(graph *commitGraph, sha string) map[string]bool {
	seen := map[string]bool{}
	stack := []string{sha}

	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		if seen[current] {
			continue
		}

		seen[current] = true
		stack = append(stack, graph.commits[current].parents...)
	}

	return seen
}

// randomGraph builds a DAG of size commits, each with one or two earlier
// commits as parents.
func randomGraph(random *rand.Rand, size int) *commitGraph {
	nodes := []node{{sha: "c0"}}

	for i := 1; i < size; i++ {
		parents := []string{fmt.Sprintf("c%d", max(0, i-1-random.IntN(3)))}
		if random.IntN(4) == 0 {
			parents = append(parents, fmt.Sprintf("c%d", random.IntN(i)))
		}

		nodes = append(nodes, node{sha: fmt.Sprintf("c%d", i), parents: slices.Compact(parents), minute: i})
	}

	return testGraph(nodes...)
}

func TestRangeEmails_MatchesSetDifferenceOfAncestors(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(3, 4))

	for trial := range 200 {
		graph := randomGraph(random, 60)
		before := fmt.Sprintf("c%d", random.IntN(60))
		after := fmt.Sprintf("c%d", random.IntN(60))

		var want []string

		excluded := ancestors(graph, before)
		for sha := range ancestors(graph, after) {
			if !excluded[sha] {
				want = append(want, sha)
			}
		}

		slices.Sort(want)

		got, ok := graph.rangeEmails(before, after, 100)
		if !ok {
			t.Fatalf("trial %d: expected an answer for %s..%s", trial, before, after)
		}

		if !slices.Equal(shas(got), want) {
			t.Fatalf("trial %d: %s..%s: expected %v, got %v", trial, before, after, want, shas(got))
		}
	}
}

func TestNewestEmails_ListsByCommitDateAcrossAMerge(t *testing.T) {
	t.Parallel()

	got, ok := mergedFeature().newestEmails("M", 3)
	if !ok || !slices.Equal(got, []string{"M@example.com", "F2@example.com", "B@example.com"}) {
		t.Errorf("expected M, F2 then B, got %v (%v)", got, ok)
	}
}

func TestNewestEmails_ListsAShortHistoryWhole(t *testing.T) {
	t.Parallel()

	got, ok := mergedFeature().newestEmails("F2", 10)
	if !ok || !slices.Equal(got, []string{"F2@example.com", "F1@example.com", "A@example.com"}) {
		t.Errorf("expected F2, F1 then A, got %v (%v)", got, ok)
	}
}

func TestNewestEmails_RefusesTiesOnTheFrontier(t *testing.T) {
	t.Parallel()

	graph := testGraph(
		node{sha: "A", minute: 0},
		node{sha: "B", parents: []string{"A"}, minute: 1},
		node{sha: "C", parents: []string{"A"}, minute: 1},
		node{sha: "M", parents: []string{"B", "C"}, minute: 2},
	)

	if got, ok := graph.newestEmails("M", 2); ok {
		t.Errorf("expected no answer when B and C share a commit date, got %v", got)
	}

	if got, ok := graph.newestEmails("M", 1); !ok || len(got) != 1 {
		t.Errorf("expected the merge alone to be answerable, got %v (%v)", got, ok)
	}
}

func TestNewestEmails_RefusesCommitsTheGraphLacks(t *testing.T) {
	t.Parallel()

	graph := testGraph(node{sha: "B", parents: []string{"A"}, minute: 1})

	if got, ok := graph.newestEmails("B", 2); ok {
		t.Errorf("expected no answer past a missing parent, got %v", got)
	}

	if got, ok := graph.newestEmails("gone", 2); ok {
		t.Errorf("expected no answer for a missing head, got %v", got)
	}
}

func TestPushEmails_TreatsAMissingOldHeadAsANewRef(t *testing.T) {
	t.Parallel()

	got, ok := mergedFeature().pushEmails(nullSHA, "F2", 2)
	if !ok || !slices.Equal(got, []string{"F2@example.com", "F1@example.com"}) {
		t.Errorf("expected the newest 2 commits of F2, got %v (%v)", got, ok)
	}
}
