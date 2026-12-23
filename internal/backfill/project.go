package backfill

import (
	"context"
	"errors"
	"slices"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// projectWalk is the walk of one project's history. Only its own goroutine
// touches it.
type projectWalk struct {
	owner   *runner
	history *eventsapi.Walk
	// counter returns the count of the phase being walked.
	counter func(*Report) *int
	// cursor is where the walk stands once the buffered records are
	// processed.
	cursor projectCursor
	// buffered holds the activities of the records gathered since the last
	// flush.
	buffered []activity.Event
	records  int
	id       int64
}

// newProjectWalk prepares the walk of project from cursor.
func (r *runner) newProjectWalk(project *gitlab.Project, cursor projectCursor) *projectWalk {
	walk := &projectWalk{owner: r, cursor: cursor, id: project.ID}
	walk.history = &eventsapi.Walk{
		Read:       r.read,
		Commits:    eventsapi.ForProject(r.opts.Commits, project.ID),
		Actors:     r.opts.Actors,
		Path:       project.PathWithNamespace,
		ProjectID:  project.ID,
		Since:      r.opts.Since,
		Until:      r.opts.Until,
		EventsFrom: cursor.eventsFloor(r.opts.Since),
		Handle:     walk.handle,
	}

	return walk
}

// projectPhase is one of the pulls a project's history is read in.
type projectPhase struct {
	walk    func(ctx context.Context) error
	counter func(*Report) *int
	name    phase
}

// phases lists the pulls in the order they run. New phases go at the end,
// to keep saved cursors valid.
func (w *projectWalk) phases() []projectPhase {
	return []projectPhase{
		{name: phaseEvents, walk: w.history.Events, counter: func(r *Report) *int { return &r.Events }},
		{name: phasePipelines, walk: w.walkPipelines, counter: func(r *Report) *int { return &r.Pipelines }},
		{name: phaseMergeRequests, walk: w.history.MergeRequests, counter: func(r *Report) *int { return &r.MergeRequests }},
		{name: phaseReleases, walk: w.history.Releases, counter: func(r *Report) *int { return &r.Releases }},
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

			err := w.owner.checkpoint(w.id, w.cursor, 0, nil)
			if err != nil {
				return err
			}
		}

		w.counter = current.counter

		err := current.walk(ctx)

		// What was read before a failure is kept.
		flushErr := w.flush(ctx)
		if flushErr != nil {
			return errors.Join(err, flushErr)
		}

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

// handle replays one record of the shared walk, moving the date cursor
// along with the events.
func (w *projectWalk) handle(ctx context.Context, occurredAt time.Time, activities []activity.Event) error {
	if w.cursor.Phase == phaseEvents {
		w.cursor.advanceEvents(occurredAt)
	}

	return w.replay(ctx, activities)
}

// replay buffers one record's activities, processing the buffer once it is
// full.
func (w *projectWalk) replay(ctx context.Context, activities []activity.Event) error {
	w.buffered = append(w.buffered, activities...)
	w.records++

	if max(w.records, len(w.buffered)) < batchSize {
		return nil
	}

	return w.flush(ctx)
}

// flush empties the buffer, processing its activities, then counts its
// records and saves the project's cursor.
func (w *projectWalk) flush(ctx context.Context) error {
	activities, records := w.buffered, w.records
	w.buffered, w.records = nil, 0

	if records == 0 {
		return nil
	}

	err := w.owner.process(ctx, activities)
	if err != nil {
		return err
	}

	return w.owner.checkpoint(w.id, w.cursor, records, w.counter)
}
