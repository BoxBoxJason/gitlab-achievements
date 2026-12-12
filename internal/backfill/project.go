package backfill

import (
	"context"
	"slices"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// projectWalk is the walk of one project's history. Only its own goroutine
// touches it.
type projectWalk struct {
	owner *runner
	// commits credits pushers with their commits, scoped to the project.
	commits eventsapi.CommitAuthorship
	// path is the project's path, which wiki page keys use.
	path   string
	cursor projectCursor
	id     int64
}

// newProjectWalk prepares the walk of project from cursor.
func (r *runner) newProjectWalk(project *gitlab.Project, cursor projectCursor) *projectWalk {
	return &projectWalk{
		owner:   r,
		commits: eventsapi.ForProject(r.opts.Commits, project.ID, r.opts.Since),
		path:    project.PathWithNamespace,
		cursor:  cursor,
		id:      project.ID,
	}
}

// projectPhase is one of the pulls a project's history is read in.
type projectPhase struct {
	walk func(ctx context.Context) error
	name phase
}

// phases lists the pulls in the order they run. New phases go at the end,
// to keep saved cursors valid.
func (w *projectWalk) phases() []projectPhase {
	return []projectPhase{
		{name: phaseEvents, walk: w.walkEvents},
		{name: phasePipelines, walk: w.walkPipelines},
		{name: phaseMergeRequests, walk: w.walkMergeRequests},
		{name: phaseReleases, walk: w.walkReleases},
	}
}

// run reads the project's history phase by phase, resuming at the saved
// phase. A project that cannot be read is skipped.
func (w *projectWalk) run(ctx context.Context) error {
	phases := w.phases()

	start := max(slices.IndexFunc(phases, func(p projectPhase) bool { return p.name == w.cursor.Phase }), 0)

	for _, current := range phases[start:] {
		if current.name != w.cursor.Phase {
			w.cursor = projectCursor{Phase: current.name}

			err := w.owner.checkpoint(w.id, w.cursor, nil)
			if err != nil {
				return err
			}
		}

		err := current.walk(ctx)
		if err != nil {
			return w.handleError(string(current.name), err)
		}
	}

	return w.owner.finish(w.id, countWalked)
}

// handleError skips the project on a not-found or permission error, and
// returns any other error.
func (w *projectWalk) handleError(phaseName string, err error) error {
	if !gitlabclient.IsNotFound(err) && !gitlabclient.IsPermissionError(err) {
		return err
	}

	zap.L().Warn("skipping project this app cannot read",
		zap.Int64("project_id", w.id),
		zap.String("phase", phaseName),
		zap.Error(err),
	)

	return w.owner.finish(w.id, countSkipped)
}

// counted records one more record processed, with the project's cursor.
func (w *projectWalk) counted(count func(*Report)) error {
	return w.owner.checkpoint(w.id, w.cursor, count)
}
