package reconcile

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

const (
	// completedStateKey is the db.SyncState key holding the moment the last
	// successful reconciliation pass began.
	completedStateKey = "reconcile:completed_at"
	// watermarkSlack is how far before the last successful pass the next one
	// reaches, to absorb clock skew between the app and GitLab.
	watermarkSlack = time.Hour
)

// CompletedAt reports when the last successful reconciliation pass began,
// and whether there has been one.
func CompletedAt(conn *gorm.DB) (time.Time, bool, error) {
	var state db.SyncState

	err := conn.Where("key = ?", completedStateKey).First(&state).Error

	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return time.Time{}, false, nil
	case err != nil:
		return time.Time{}, false, fmt.Errorf("failed to load the reconciliation watermark: %w", err)
	}

	completedAt, err := time.Parse(time.RFC3339, state.Value)
	if err != nil {
		return time.Time{}, false, fmt.Errorf(
			"stored reconciliation watermark %q is not an RFC 3339 timestamp: %w", state.Value, err)
	}

	return completedAt, true, nil
}

// window resolves the start of the span a pass covers: the look-back, or
// the last successful pass minus watermarkSlack when that is earlier. It
// also returns the gap, how much the window was widened beyond the
// look-back.
//
// Proof: REC-1 in _proofs/Proofs/Sync/Reconcile.lean.
func window(conn *gorm.DB, startedAt time.Time, lookback time.Duration) (time.Time, time.Duration, error) {
	since := startedAt.Add(-lookback)

	completedAt, found, err := CompletedAt(conn)
	if err != nil {
		return time.Time{}, 0, err
	}

	if !found {
		return since, 0, nil
	}

	fromWatermark := completedAt.Add(-watermarkSlack)
	if !fromWatermark.Before(since) {
		return since, 0, nil
	}

	return fromWatermark, since.Sub(fromWatermark), nil
}

// markCompleted records startedAt, when the pass began, as the watermark.
func markCompleted(conn *gorm.DB, startedAt time.Time) error {
	value := startedAt.UTC().Format(time.RFC3339)

	var state db.SyncState

	err := conn.Where("key = ?", completedStateKey).First(&state).Error

	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		err = conn.Create(&db.SyncState{Key: completedStateKey, Value: value}).Error
	case err != nil:
		return fmt.Errorf("failed to load the reconciliation watermark: %w", err)
	default:
		state.Value = value
		err = conn.Save(&state).Error
	}

	if err != nil {
		return fmt.Errorf("failed to persist the reconciliation watermark: %w", err)
	}

	return nil
}
