package eventsapi

import (
	"context"
	"errors"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
)

const (
	// commitPageSize is how many commits each listing page carries.
	commitPageSize = 100
	// graphPageSlack multiplies the pages of a project's default branch to
	// estimate its graph's cost, since the graph also lists other refs.
	graphPageSlack = 2
	// graphSizeCap is how many times its estimated size a graph may grow
	// before it is abandoned.
	graphSizeCap = 3
	// minGraphLookups is how many commit requests a project makes before
	// its graph's cost is estimated.
	minGraphLookups = 2
)

// ForProject returns a CommitAuthorship for the pushes of projectID, which
// shares the counter's email cache. With WithCommitGraph, once the
// project's pushes have cost as many commit requests as listing its
// commits from since on would, it lists them and answers later pushes from
// that graph. Otherwise it returns the counter itself.
func (c *Counter) ForProject(projectID int64, since time.Time) CommitAuthorship {
	if c.graphs == nil {
		return c
	}

	return &projectCounter{counter: c, projectID: projectID, since: since}
}

// projectCounter is a Counter scoped to one project's pushes. It is not
// safe for concurrent use.
type projectCounter struct {
	since   time.Time
	counter *Counter
	graph   *commitGraph
	// budget is how many commit requests the graph is expected to cost: 0
	// before it is estimated, negative when no graph is to be built.
	budget    int
	lookups   int
	projectID int64
}

// Authored is Counter.Authored, answered from the project's graph once it
// is built.
func (p *projectCounter) Authored(ctx context.Context, push *Push) (int64, error) {
	if push.ProjectID != p.projectID {
		return p.counter.Authored(ctx, push)
	}

	return p.counter.countAuthored(ctx, push, p.authorEmails)
}

// authorEmails returns the author emails of the push's commits, from the
// push itself when complete, else from the graph when it can answer, else
// from one commits request.
func (p *projectCounter) authorEmails(ctx context.Context, push *Push) ([]string, error) {
	if int64(len(push.AuthorEmails)) >= push.Total {
		return push.AuthorEmails, nil
	}

	if p.graph != nil {
		emails, ok := p.graph.pushEmails(push.Before, push.After, int(min(push.Total, maxInspectedCommits)))
		if ok {
			return emails, nil
		}
	}

	emails, err := p.counter.authorEmails(ctx, push)
	if err != nil {
		return nil, err
	}

	p.lookups++
	p.considerGraph(ctx)

	return emails, nil
}

// considerGraph builds the project's graph once the commit requests made
// reach its estimated cost.
func (p *projectCounter) considerGraph(ctx context.Context) {
	if p.graph != nil || p.budget < 0 || p.lookups < minGraphLookups {
		return
	}

	if p.budget == 0 {
		p.budget = p.estimateBudget(ctx)
	}

	if p.budget < 0 || p.lookups < p.budget {
		return
	}

	graph, err := fetchCommitGraph(ctx, p.counter.graphs, p.projectID, p.since, p.budget*commitPageSize*graphSizeCap)
	if err != nil {
		p.budget = -1

		if !errors.Is(err, errGraphTooLarge) && ctx.Err() == nil {
			zap.L().Warn("could not list a project's commits, its pushes keep one commit request each",
				zap.Int64("project_id", p.projectID), zap.Error(err))
		}

		return
	}

	p.graph = graph
}

// estimateBudget returns how many commit pages the project's graph is
// expected to take, or -1 when its commit count is unknown.
func (p *projectCounter) estimateBudget(ctx context.Context) int {
	project, err := p.counter.graphs.GetProject(p.projectID, &gitlab.GetProjectOptions{Statistics: new(true)}, gitlab.WithContext(ctx))
	if err != nil || project.Statistics == nil || project.Statistics.CommitCount <= 0 {
		return -1
	}

	pages := (project.Statistics.CommitCount + commitPageSize - 1) / commitPageSize

	return int(pages) * graphPageSlack
}
