//proof:target internal/eventsapi

package eventsapi

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
)

// graphRandom builds a random graph of n commits, each with up to three
// parents among the older ones, a few of them missing from the graph when
// incomplete is set. Each commit's author email is its SHA.
func graphRandom(random *rand.Rand, n int, incomplete bool) *commitGraph {
	graph := &commitGraph{commits: map[string]*graphCommit{}}

	for i := range n {
		sha := "c" + strconv.Itoa(i)
		commit := &graphCommit{authorEmail: sha}

		if i > 0 {
			for range 1 + random.IntN(3) {
				parent := "c" + strconv.Itoa(random.IntN(i))
				if incomplete && random.IntN(25) == 0 {
					parent = "missing" + strconv.Itoa(i)
				}

				if !slices.Contains(commit.parents, parent) {
					commit.parents = append(commit.parents, parent)
				}
			}
		}

		graph.commits[sha] = commit
	}

	return graph
}

// graphAncestors returns sha and every ancestor the graph holds.
func graphAncestors(graph *commitGraph, sha string) map[string]bool {
	seen := map[string]bool{}
	stack := []string{sha}

	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		if _, ok := graph.commits[top]; !ok || seen[top] {
			continue
		}

		seen[top] = true
		stack = append(stack, graph.commits[top].parents...)
	}

	return seen
}

// TestProofCommitGraph checks GRAPH-4 and the incomplete flags on
// computeGenerations, and GRAPH-1 to GRAPH-3 on rangeEmails: over random
// graphs, a range between complete heads is answered, and is exactly the
// commits reachable from after and not from before.
func TestProofCommitGraph(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(19, 20))

	for run := range 300 {
		incomplete := run%3 == 0
		graph := graphRandom(random, 2+random.IntN(60), incomplete)
		graph.computeGenerations()

		for sha, commit := range graph.commits {
			if commit.generation <= 0 {
				t.Fatalf("run %d: %s has generation %d", run, sha, commit.generation)
			}

			for _, parent := range commit.parents {
				if known, ok := graph.commits[parent]; ok && known.generation >= commit.generation {
					t.Fatalf("run %d: %s has generation %d, its parent %s %d", run, sha, commit.generation, parent, known.generation)
				}
			}

			missing := false

			for ancestor := range graphAncestors(graph, sha) {
				for _, parent := range graph.commits[ancestor].parents {
					_, known := graph.commits[parent]
					missing = missing || !known
				}
			}

			if commit.incomplete != missing {
				t.Fatalf("run %d: %s is incomplete %v, an ancestor is missing %v", run, sha, commit.incomplete, missing)
			}
		}

		for range 20 {
			before := "c" + strconv.Itoa(random.IntN(len(graph.commits)))
			after := "c" + strconv.Itoa(random.IntN(len(graph.commits)))

			emails, ok := graph.rangeEmails(before, after, len(graph.commits))

			if !graph.complete(before) || !graph.complete(after) {
				if ok && before != after {
					t.Fatalf("run %d: %s..%s answered over an incomplete head", run, before, after)
				}

				continue
			}

			if !ok {
				t.Fatalf("run %d: %s..%s was not answered", run, before, after)
			}

			fromBefore := graphAncestors(graph, before)

			var want []string

			for sha := range graphAncestors(graph, after) {
				if !fromBefore[sha] {
					want = append(want, sha)
				}
			}

			slices.Sort(want)
			slices.Sort(emails)

			if !slices.Equal(emails, want) {
				t.Fatalf("run %d: %s..%s is %v, want %v", run, before, after, emails, want)
			}
		}
	}
}
