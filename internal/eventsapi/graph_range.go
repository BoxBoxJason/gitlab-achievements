package eventsapi

// Walk flags of rangeEmails.
const (
	// reachedFromAfter marks a commit reachable from the push's new head.
	reachedFromAfter uint8 = 1 << iota
	// reachedFromBefore marks a commit reachable from the push's old head.
	reachedFromBefore
)

// rangeEmails returns the author emails of before..after, the commits
// reachable from after but not from before, when there are at most limit
// of them. It reports false when the range is larger, or when either head
// or one of its ancestors is missing from the graph.
//
// Commits are visited by decreasing generation, so every descendant of a
// commit is visited before it and its flags are final when it is visited.
//
// Proof: GRAPH-1 in _proofs/Proofs/Events/CommitGraph.lean.
func (g *commitGraph) rangeEmails(before, after string, limit int) ([]string, bool) {
	if before == after {
		return nil, true
	}

	walk := &rangeWalk{
		graph:   g,
		flags:   map[string]uint8{},
		visited: map[string]bool{},
		queue:   newMaxHeap(func(sha string) int64 { return int64(g.commits[sha].generation) }),
	}

	if !walk.reach(after, reachedFromAfter) || !walk.reach(before, reachedFromBefore) {
		return nil, false
	}

	var emails []string

	for walk.interesting > 0 {
		sha := walk.queue.pop()
		flags := walk.flags[sha]
		walk.visited[sha] = true

		if flags == reachedFromAfter {
			walk.interesting--

			emails = append(emails, g.commits[sha].authorEmail)
			if len(emails) > limit {
				return nil, false
			}
		}

		for _, parent := range g.commits[sha].parents {
			if !walk.reach(parent, flags) {
				return nil, false
			}
		}
	}

	return emails, true
}

// complete reports whether the graph holds sha and all its ancestors.
func (g *commitGraph) complete(sha string) bool {
	commit, ok := g.commits[sha]

	return ok && !commit.incomplete
}

// rangeWalk is the state of one rangeEmails walk.
type rangeWalk struct {
	graph   *commitGraph
	flags   map[string]uint8
	visited map[string]bool
	queue   *maxHeap[string]
	// interesting counts queued commits reached from after only.
	interesting int
}

// reach adds flags to sha, queueing it when first reached. It reports false
// for a commit the graph does not hold with all its ancestors, or one
// already visited whose flags would change.
func (w *rangeWalk) reach(sha string, flags uint8) bool {
	if !w.graph.complete(sha) {
		return false
	}

	old := w.flags[sha]
	updated := old | flags

	if updated == old {
		return true
	}

	if w.visited[sha] {
		return false
	}

	w.flags[sha] = updated

	switch old {
	case 0:
		w.queue.push(sha)
	case reachedFromAfter:
		w.interesting--
	default:
	}

	if updated == reachedFromAfter {
		w.interesting++
	}

	return true
}

// newestEmails returns the author emails of the newest limit commits of
// after's history, in the order git log lists them: by commit date from
// the frontier of commits not yet listed. It reports false when two commits
// on the frontier share a commit date, since their order is then git's
// choice, or when the walk meets a commit the graph does not hold.
//
// Proof: NEWEST-1 in _proofs/Proofs/Events/NewestCommits.lean.
func (g *commitGraph) newestEmails(after string, limit int) ([]string, bool) {
	if _, ok := g.commits[after]; !ok {
		return nil, false
	}

	queue := newMaxHeap(func(sha string) int64 { return g.commits[sha].committedAt.Unix() })
	queue.push(after)

	queued := map[string]bool{after: true}

	var emails []string

	for len(emails) < limit && queue.size() > 0 {
		sha := queue.pop()

		commit := g.commits[sha]
		if queue.size() > 0 && g.commits[queue.peek()].committedAt.Equal(commit.committedAt) {
			return nil, false
		}

		emails = append(emails, commit.authorEmail)

		if len(emails) == limit {
			break
		}

		for _, parentSHA := range commit.parents {
			if _, known := g.commits[parentSHA]; !known {
				return nil, false
			}

			if !queued[parentSHA] {
				queued[parentSHA] = true
				queue.push(parentSHA)
			}
		}
	}

	return emails, true
}
