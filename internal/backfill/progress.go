package backfill

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

const (
	// progressStateKey is the db.SyncState key the resumable cursor of an
	// in-flight backfill is stored under.
	progressStateKey = "backfill:progress"
	// completedStateKey is the db.SyncState key holding the moment the walk
	// last completed.
	completedStateKey = "backfill:completed_at"
	// cursorDateLayout is the date granularity the events cursor is kept
	// at, matching the granularity GitLab's Events API filters accept.
	cursorDateLayout = time.DateOnly
)

// phase names the per-project pull a backfill was in the middle of.
type phase string

const (
	// phaseEvents is the project's Events API walk (commits, merge
	// requests, issues, notes).
	phaseEvents phase = "events"
	// phasePipelines is the project's pipeline walk, which the Events API
	// doesn't cover.
	phasePipelines phase = "pipelines"
	// phaseMergeRequests is the project's merged merge requests, which
	// credit their authors where the Events API only names the merger.
	phaseMergeRequests phase = "merge_requests"
	// phaseReleases is the project's releases, which only the releases API
	// reports.
	phaseReleases phase = "releases"
)

// progress is a backfill's resumable position, stored as one JSON
// db.SyncState row. Resuming mid-project re-reads at most one day of events
// and re-lists the pipelines already seen.
type progress struct {
	// InFlight holds the cursors of the projects started but not finished,
	// by project ID.
	InFlight map[int64]projectCursor `json:"in_flight,omitempty"`
	// EventsCursor, Phase, CurrentProjectID and LastPipelineID are the one
	// in-flight project of progress saved by earlier versions.
	EventsCursor string `json:"events_cursor,omitempty"`
	Phase        phase  `json:"phase,omitempty"`
	// LastProjectID is the ID up to which every project is finished.
	LastProjectID int64 `json:"last_project_id,omitempty"`
	// ListedUpTo is the highest project ID listed. The projects above
	// LastProjectID and up to ListedUpTo that are not in InFlight are
	// finished.
	ListedUpTo       int64 `json:"listed_up_to,omitempty"`
	CurrentProjectID int64 `json:"current_project_id,omitempty"`
	LastPipelineID   int64 `json:"last_pipeline_id,omitempty"`
}

// projectCursor is where an in-flight project's walk stands.
type projectCursor struct {
	// EventsCursor is the date of the last event processed, in
	// cursorDateLayout format.
	EventsCursor string `json:"events_cursor,omitempty"`
	// Phase is which per-project pull was in flight.
	Phase phase `json:"phase,omitempty"`
	// LastPipelineID is the highest pipeline ID processed.
	LastPipelineID int64 `json:"last_pipeline_id,omitempty"`
}

// upgrade moves the in-flight project of progress saved by earlier
// versions into InFlight.
func (p *progress) upgrade() {
	if p.CurrentProjectID == 0 {
		return
	}

	if p.InFlight == nil {
		p.InFlight = map[int64]projectCursor{}
	}

	p.InFlight[p.CurrentProjectID] = projectCursor{EventsCursor: p.EventsCursor, Phase: p.Phase, LastPipelineID: p.LastPipelineID}
	p.CurrentProjectID, p.EventsCursor, p.Phase, p.LastPipelineID = 0, "", "", 0
}

// eventsFloor returns the earliest date the project's event walk still
// needs to cover. A zero time means no lower bound.
func (c *projectCursor) eventsFloor(since time.Time) time.Time {
	cursor, err := time.Parse(cursorDateLayout, c.EventsCursor)
	if err != nil {
		return since
	}

	if since.IsZero() || cursor.After(since) {
		return cursor
	}

	return since
}

// advanceEvents moves the events cursor forward to the date of occurredAt.
// It never moves backwards.
func (c *projectCursor) advanceEvents(occurredAt time.Time) {
	if !occurredAt.IsZero() {
		c.EventsCursor = max(c.EventsCursor, occurredAt.Format(cursorDateLayout))
	}
}

// CompletedAt reports when the instance's history was last walked end to
// end, and whether it ever was.
func CompletedAt(conn *gorm.DB) (time.Time, bool, error) {
	value, err := loadState(conn, completedStateKey)
	if err != nil || value == "" {
		return time.Time{}, false, err
	}

	completedAt, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("stored backfill completion watermark %q is not an RFC 3339 timestamp: %w", value, err)
	}

	return completedAt, true, nil
}

// markCompleted records completedAt as the moment the walk finished and
// drops the now-meaningless in-flight cursor.
func markCompleted(conn *gorm.DB, completedAt time.Time) error {
	err := saveState(conn, completedStateKey, completedAt.UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}

	return clearProgress(conn)
}

// loadProgress reads the saved cursor, returning a zero progress when no
// backfill has started yet.
func loadProgress(conn *gorm.DB) (progress, error) {
	var saved progress

	value, err := loadState(conn, progressStateKey)
	if err != nil || value == "" {
		return saved, err
	}

	err = json.Unmarshal([]byte(value), &saved)
	if err != nil {
		return progress{}, fmt.Errorf("stored backfill progress %q is not valid JSON: %w", value, err)
	}

	saved.upgrade()

	return saved, nil
}

// saveProgress persists the cursor a resumed run picks up from.
func saveProgress(conn *gorm.DB, saved *progress) error {
	encoded, err := json.Marshal(saved)
	if err != nil {
		return fmt.Errorf("failed to encode backfill progress: %w", err)
	}

	return saveState(conn, progressStateKey, string(encoded))
}

// clearProgress removes the in-flight cursor.
func clearProgress(conn *gorm.DB) error {
	err := conn.Where("key = ?", progressStateKey).Delete(&db.SyncState{}).Error
	if err != nil {
		return fmt.Errorf("failed to clear backfill progress: %w", err)
	}

	return nil
}

// loadState reads a db.SyncState value by key, or "" when it does not
// exist.
func loadState(conn *gorm.DB, key string) (string, error) {
	var state db.SyncState

	err := conn.Where("key = ?", key).First(&state).Error

	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("failed to load sync state %q: %w", key, err)
	default:
		return state.Value, nil
	}
}

// saveState writes a db.SyncState value, creating the row on first use and
// overwriting it thereafter.
func saveState(conn *gorm.DB, key, value string) error {
	var state db.SyncState

	err := conn.Where("key = ?", key).First(&state).Error

	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		err = conn.Create(&db.SyncState{Key: key, Value: value}).Error
	case err != nil:
		return fmt.Errorf("failed to load sync state %q: %w", key, err)
	default:
		state.Value = value
		err = conn.Save(&state).Error
	}

	if err != nil {
		return fmt.Errorf("failed to persist sync state %q: %w", key, err)
	}

	return nil
}
