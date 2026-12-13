package eventsapi

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

func TestRangeEmails_RefusesAnOldHeadWithAMissingAncestor(t *testing.T) {
	t.Parallel()

	// R-C-A, R-Y-H and C-P-B-H, with P missing: H..A is only A, but B's
	// generation is too low for the walk to visit it before stopping.
	graph := testGraph(
		node{sha: "R", minute: 0},
		node{sha: "C", parents: []string{"R"}, minute: 1},
		node{sha: "A", parents: []string{"C"}, minute: 2},
		node{sha: "B", parents: []string{"P"}, minute: 4},
		node{sha: "Y", parents: []string{"R"}, minute: 5},
		node{sha: "H", parents: []string{"B", "Y"}, minute: 6},
	)

	if got, ok := graph.rangeEmails("H", "A", 100); ok {
		t.Errorf("expected no answer past a missing ancestor of the old head, got %v", shas(got))
	}
}

func TestRangeEmails_NeverAnswersWronglyWithACommitMissing(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(5, 6))

	for trial := range 2000 {
		full := randomGraph(random, 30)
		before := fmt.Sprintf("c%d", random.IntN(30))
		after := fmt.Sprintf("c%d", random.IntN(30))
		dropped := fmt.Sprintf("c%d", random.IntN(30))

		var want []string

		excluded := ancestors(full, before)
		for sha := range ancestors(full, after) {
			if !excluded[sha] {
				want = append(want, sha)
			}
		}

		slices.Sort(want)

		partial := &commitGraph{commits: map[string]*graphCommit{}}
		for sha, commit := range full.commits {
			if sha != dropped {
				partial.commits[sha] = &graphCommit{authorEmail: commit.authorEmail, parents: commit.parents}
			}
		}

		partial.computeGenerations()

		got, ok := partial.rangeEmails(before, after, 100)
		if ok && !slices.Equal(shas(got), want) {
			t.Fatalf("trial %d: %s..%s without %s: expected %v or no answer, got %v", trial, before, after, dropped, want, shas(got))
		}
	}
}
