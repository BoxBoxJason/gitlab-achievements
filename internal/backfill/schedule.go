package backfill

import (
	"context"
	"fmt"
	"sync"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// runner carries the state one Run shares between its project walks. mu
// guards everything but read, processor, conn and opts.
type runner struct {
	read      eventsapi.Reader
	processor activity.Processor
	conn      *gorm.DB
	// pending holds the projects being walked.
	pending  map[int64]bool
	progress progress
	opts     Options
	report   Report
	// listedUpTo is the highest project ID this run listed.
	listedUpTo int64
	// sinceFlush counts records processed since the progress was
	// persisted.
	sinceFlush int
	mu         sync.Mutex
}

// newRunner builds the runner of a walk resuming from saved.
func newRunner(read eventsapi.Reader, conn *gorm.DB, processor activity.Processor, opts *Options, saved *progress) *runner {
	resumed := *saved
	if resumed.InFlight == nil {
		resumed.InFlight = map[int64]projectCursor{}
	}

	return &runner{
		read:       read,
		conn:       conn,
		processor:  processor,
		opts:       *opts,
		progress:   resumed,
		pending:    map[int64]bool{},
		listedUpTo: saved.LastProjectID,
	}
}

// walkProjects lists every project above the saved watermark in ascending
// ID order and walks the group-owned ones not finished yet, up to
// Options.Concurrency at a time. The first project error stops the walk.
func (r *runner) walkProjects(ctx context.Context) error {
	opt := &gitlab.ListProjectsOptions{
		ListOptions: gitlab.ListOptions{
			Pagination: eventsapi.KeysetPagination,
			PerPage:    eventsapi.PageSize,
			OrderBy:    "id",
			Sort:       "asc",
		},
		Simple: new(true),
	}

	// Copied so the filter keeps its starting value as the cursor
	// advances.
	if resumeAfter := r.progress.LastProjectID; resumeAfter > 0 {
		opt.IDAfter = &resumeAfter
	}

	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(max(r.opts.Concurrency, 1))

	var listErr error

	for project, err := range r.read.ListProjects(opt, gitlab.WithContext(groupCtx)) {
		if err != nil {
			listErr = fmt.Errorf("failed to list projects: %w", err)

			break
		}

		if groupCtx.Err() != nil {
			listErr = fmt.Errorf("stopped listing projects: %w", groupCtx.Err())

			break
		}

		cursor, walk := r.list(project)
		if !walk {
			continue
		}

		group.Go(func() error {
			return r.newProjectWalk(project, cursor).run(groupCtx)
		})
	}

	err := group.Wait()
	if err != nil {
		return fmt.Errorf("failed to walk projects: %w", err)
	}

	return listErr
}

// list records a listed project and reports whether it is to be walked,
// with the cursor to resume it from.
func (r *runner) list(project *gitlab.Project) (projectCursor, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.listedUpTo = max(r.listedUpTo, project.ID)

	cursor, resumed := r.progress.InFlight[project.ID]
	if !resumed && project.ID <= r.progress.ListedUpTo {
		return projectCursor{}, false
	}

	r.progress.ListedUpTo = max(r.progress.ListedUpTo, project.ID)

	if !gitlabclient.ProjectOwnedByGroup(project) {
		r.report.ProjectsSkipped++

		return projectCursor{}, false
	}

	r.pending[project.ID] = true

	if !resumed {
		cursor = projectCursor{Phase: phaseEvents}
		r.progress.InFlight[project.ID] = cursor
	}

	return cursor, true
}

// checkpoint records a project's cursor and adds the records processed since
// its last checkpoint to counter, persisting the progress once enough records
// have gone by.
func (r *runner) checkpoint(projectID int64, cursor projectCursor, records int, counter func(*Report) *int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.progress.InFlight[projectID] = cursor

	if records == 0 {
		return nil
	}

	*counter(&r.report) += records

	r.sinceFlush += records
	if r.sinceFlush < progressFlushRecords {
		return nil
	}

	return r.flushLocked()
}

// countWalked and countSkipped count a finished project in a Report.
func countWalked(report *Report)  { report.Projects++ }
func countSkipped(report *Report) { report.ProjectsSkipped++ }

// finish records a project as finished, counts it, and persists the
// progress.
func (r *runner) finish(projectID int64, count func(*Report)) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.pending, projectID)
	delete(r.progress.InFlight, projectID)
	count(&r.report)

	return r.flushLocked()
}

// flush persists the progress a resumed run picks up from.
func (r *runner) flush() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.flushLocked()
}

// flushLocked drops the cursors of in-flight projects this run listed past
// without walking, advances the watermark, and persists the progress. r.mu
// must be held.
//
// Proof: BACK-1, BACK-2 in _proofs/Proofs/Sync/Backfill.lean.
func (r *runner) flushLocked() error {
	r.sinceFlush = 0

	watermark := r.progress.ListedUpTo

	for projectID := range r.progress.InFlight {
		if projectID <= r.listedUpTo && !r.pending[projectID] {
			delete(r.progress.InFlight, projectID)

			continue
		}

		watermark = min(watermark, projectID-1)
	}

	r.progress.LastProjectID = max(r.progress.LastProjectID, watermark)

	return saveProgress(r.conn, &r.progress)
}
