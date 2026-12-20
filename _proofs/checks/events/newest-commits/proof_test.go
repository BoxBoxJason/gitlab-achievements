//proof:target internal/eventsapi

package eventsapi

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
	"time"
)

// newestListing lists after's history newest first from the frontier, as
// git log does. It reports false when the next pick is not forced, two
// frontier commits sharing the newest date, or a listed commit has a parent
// the graph does not hold.
func newestListing(graph *commitGraph, after string, limit int) ([]string, bool) {
	if _, ok := graph.commits[after]; !ok {
		return nil, false
	}

	frontier := []string{after}
	listed := map[string]bool{after: true}

	var emails []string

	for len(emails) < limit && len(frontier) > 0 {
		newest := slices.MaxFunc(frontier, func(a, b string) int {
			return graph.commits[a].committedAt.Compare(graph.commits[b].committedAt)
		})

		for _, sha := range frontier {
			if sha != newest && graph.commits[sha].committedAt.Equal(graph.commits[newest].committedAt) {
				return nil, false
			}
		}

		frontier = slices.DeleteFunc(frontier, func(sha string) bool { return sha == newest })
		emails = append(emails, graph.commits[newest].authorEmail)

		if len(emails) == limit {
			break
		}

		for _, parent := range graph.commits[newest].parents {
			if _, known := graph.commits[parent]; !known {
				return nil, false
			}

			if !listed[parent] {
				listed[parent] = true
				frontier = append(frontier, parent)
			}
		}
	}

	return emails, true
}

// TestProofNewestCommits checks NEWEST-1: over random graphs whose commit
// dates often tie, newestEmails answers exactly when every pick is forced,
// and then lists what git log would.
func TestProofNewestCommits(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(21, 22))
	base := time.Date(2024, time.May, 3, 10, 0, 0, 0, time.UTC)

	for run := range 400 {
		graph := &commitGraph{commits: map[string]*graphCommit{}}
		n := 1 + random.IntN(40)
		spread := 1 + random.IntN(200)

		for i := range n {
			sha := "c" + strconv.Itoa(i)
			commit := &graphCommit{authorEmail: sha, committedAt: base.Add(time.Duration(random.IntN(spread)) * time.Second)}

			for range random.IntN(3) {
				if i > 0 {
					commit.parents = append(commit.parents, "c"+strconv.Itoa(random.IntN(i)))
				}
			}

			if run%5 == 0 && random.IntN(20) == 0 {
				commit.parents = append(commit.parents, "missing")
			}

			graph.commits[sha] = commit
		}

		for range 10 {
			after := "c" + strconv.Itoa(random.IntN(n))
			limit := 1 + random.IntN(n+2)

			got, gotOK := graph.newestEmails(after, limit)
			want, wantOK := newestListing(graph, after, limit)

			if gotOK != wantOK || !slices.Equal(got, want) {
				t.Fatalf("run %d: newest %d of %s: got %v %v, want %v %v", run, limit, after, got, gotOK, want, wantOK)
			}
		}
	}
}
