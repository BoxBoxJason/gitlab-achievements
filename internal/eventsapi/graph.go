package eventsapi

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// errGraphTooLarge reports a repository with more commits than a graph is
// allowed to hold.
var errGraphTooLarge = errors.New("repository has more commits than the graph allows")

// GraphSource lists a repository's commits and reports a project's commit
// count, satisfied by *gitlabclient.ReadClient.
type GraphSource interface {
	ListCommits(pid any, opt *gitlab.ListCommitsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Commit, error]
	GetProject(pid any, opt *gitlab.GetProjectOptions, options ...gitlab.RequestOptionFunc) (*gitlab.Project, error)
}

// graphCommit is one commit of a commitGraph.
type graphCommit struct {
	committedAt time.Time
	authorEmail string
	parents     []string
	// generation is one more than the highest generation among the
	// commit's parents in the graph, so a commit's generation always
	// exceeds its ancestors'.
	generation int
}

// commitGraph is the commits of a repository, reachable from any of its
// refs, keyed by SHA.
type commitGraph struct {
	commits map[string]*graphCommit
}

// fetchCommitGraph lists every commit of the project committed from since
// on (all of them for a zero since), refusing more than maxCommits.
func fetchCommitGraph(ctx context.Context, source GraphSource, projectID int64, since time.Time, maxCommits int) (*commitGraph, error) {
	opt := &gitlab.ListCommitsOptions{
		ListOptions: gitlab.ListOptions{PerPage: commitPageSize},
		All:         new(true),
	}

	if !since.IsZero() {
		opt.Since = &since
	}

	graph := &commitGraph{commits: map[string]*graphCommit{}}

	for commit, err := range source.ListCommits(projectID, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return nil, fmt.Errorf("failed to list the commits of project %d: %w", projectID, err)
		}

		if len(graph.commits) >= maxCommits {
			return nil, errGraphTooLarge
		}

		graph.commits[commit.ID] = &graphCommit{
			committedAt: TimeOrZero(commit.CommittedDate),
			authorEmail: commit.AuthorEmail,
			parents:     commit.ParentIDs,
		}
	}

	graph.computeGenerations()

	return graph, nil
}

// computeGenerations sets every commit's generation, walking parents first
// without recursion.
func (g *commitGraph) computeGenerations() {
	type frame struct {
		sha    string
		parent int
	}

	for sha := range g.commits {
		if g.commits[sha].generation != 0 {
			continue
		}

		stack := []frame{{sha: sha}}

		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			commit := g.commits[top.sha]

			if top.parent < len(commit.parents) {
				parentSHA := commit.parents[top.parent]
				top.parent++

				if parent, ok := g.commits[parentSHA]; ok && parent.generation == 0 {
					stack = append(stack, frame{sha: parentSHA})
				}

				continue
			}

			generation := 1

			for _, parentSHA := range commit.parents {
				if parent, ok := g.commits[parentSHA]; ok {
					generation = max(generation, parent.generation+1)
				}
			}

			commit.generation = generation
			stack = stack[:len(stack)-1]
		}
	}
}

// pushEmails returns the author emails of the commits a push delivered, as
// the newest limit commits of before..after (of after's history for a new
// ref), and whether the graph could answer exactly.
func (g *commitGraph) pushEmails(before, after string, limit int) ([]string, bool) {
	if missingSHA(before) {
		return g.newestEmails(after, limit)
	}

	return g.rangeEmails(before, after, limit)
}
