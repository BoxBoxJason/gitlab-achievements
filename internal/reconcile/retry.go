package reconcile

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// unreadStatePrefix starts the db.SyncState keys recording a project phase a
// pass could not read. The value is the RFC 3339 start of what is unread,
// then the project's path.
const unreadStatePrefix = "reconcile:unread:"

// unreadKey identifies one phase of one project.
type unreadKey struct {
	phase     string
	projectID int64
}

// unread is what a pass still owes a project phase.
type unread struct {
	since time.Time
	path  string
}

func (k unreadKey) state() string {
	return unreadStatePrefix + strconv.FormatInt(k.projectID, 10) + ":" + k.phase
}

// loadUnread returns every recorded unread project phase.
func loadUnread(conn *gorm.DB) (map[unreadKey]unread, error) {
	var states []db.SyncState

	err := conn.Where("key LIKE ?", unreadStatePrefix+"%").Find(&states).Error
	if err != nil {
		return nil, fmt.Errorf("failed to load unread projects: %w", err)
	}

	owed := make(map[unreadKey]unread, len(states))

	for index := range states {
		id, phase, found := strings.Cut(strings.TrimPrefix(states[index].Key, unreadStatePrefix), ":")
		since, path, _ := strings.Cut(states[index].Value, " ")

		projectID, idErr := strconv.ParseInt(id, 10, 64)
		sinceTime, timeErr := time.Parse(time.RFC3339, since)

		if !found || errors.Join(idErr, timeErr) != nil {
			return nil, fmt.Errorf("malformed unread project record %q: %q", states[index].Key, states[index].Value)
		}

		owed[unreadKey{phase: phase, projectID: projectID}] = unread{since: sinceTime, path: path}
	}

	return owed, nil
}

// saveUnread records that key is unread from entry.since on.
//
// Proof: REC-4 in _proofs/Proofs/Sync/Reconcile.lean.
func saveUnread(conn *gorm.DB, key unreadKey, entry unread) error {
	value := entry.since.UTC().Format(time.RFC3339) + " " + entry.path

	err := conn.Where(&db.SyncState{Key: key.state()}).
		Assign(&db.SyncState{Value: value}).
		FirstOrCreate(&db.SyncState{}).Error
	if err != nil {
		return fmt.Errorf("failed to record unread project %d: %w", key.projectID, err)
	}

	return nil
}

// clearUnread forgets key once it has been read.
func clearUnread(conn *gorm.DB, key unreadKey) error {
	err := conn.Where("key = ?", key.state()).Delete(&db.SyncState{}).Error
	if err != nil {
		return fmt.Errorf("failed to clear unread project %d: %w", key.projectID, err)
	}

	return nil
}

// walkUnread retries the unread phases of projects the listing left out.
func (r *runner) walkUnread(ctx context.Context) error {
	for _, key := range slices.SortedFunc(maps.Keys(r.unread), compareUnreadKeys) {
		entry, owed := r.unread[key]
		if !owed || r.visited[key.projectID] {
			continue
		}

		r.projectPath = entry.path

		err := r.walkProject(ctx, key.projectID)
		if err != nil {
			return err
		}
	}

	return nil
}

// walkProject re-reads one project's recent events, pipelines, merges and
// releases, each from where it was last read.
func (r *runner) walkProject(ctx context.Context, projectID int64) error {
	r.visited[projectID] = true

	phases := []struct {
		walk func(context.Context, int64, time.Time) error
		name string
	}{
		{name: "events", walk: r.walkProjectEvents},
		{name: "pipelines", walk: r.walkProjectPipelines},
		{name: "merge_requests", walk: r.walkProjectMergeRequests},
		{name: "releases", walk: r.walkProjectReleases},
	}

	var skipped bool

	for _, phase := range phases {
		key := unreadKey{phase: phase.name, projectID: projectID}
		since := r.since

		entry, owed := r.unread[key]
		if owed && entry.since.Before(since) {
			since = entry.since
		}

		err := phase.walk(ctx, projectID, since)
		if err != nil {
			err = r.handleProjectError(key, since, err)
			if err != nil {
				return err
			}

			skipped = true

			continue
		}

		if owed {
			err = clearUnread(r.conn, key)
			if err != nil {
				return err
			}

			delete(r.unread, key)
		}
	}

	if skipped {
		r.report.ProjectsSkipped++
	} else {
		r.report.Projects++
	}

	return nil
}

// handleProjectError records the phase as unread on a not-found or
// permission error, and returns any other error.
func (r *runner) handleProjectError(key unreadKey, since time.Time, err error) error {
	if !gitlabclient.IsNotFound(err) && !gitlabclient.IsPermissionError(err) {
		return err
	}

	zap.L().Warn("skipping project this app cannot read",
		zap.Int64("project_id", key.projectID),
		zap.String("phase", key.phase),
		zap.Time("unread_since", since),
		zap.Error(err),
	)

	return saveUnread(r.conn, key, unread{since: since, path: r.projectPath})
}

// forgetProject drops the unread records of a project that is no longer read.
func (r *runner) forgetProject(projectID int64) error {
	r.visited[projectID] = true

	for key := range r.unread {
		if key.projectID != projectID {
			continue
		}

		err := clearUnread(r.conn, key)
		if err != nil {
			return err
		}

		delete(r.unread, key)
	}

	return nil
}

// compareUnreadKeys orders unread phases by project, then phase.
func compareUnreadKeys(a, b unreadKey) int {
	return cmp.Or(cmp.Compare(a.projectID, b.projectID), cmp.Compare(a.phase, b.phase))
}
