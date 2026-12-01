package exclusion

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// OptOut records that gitlabUserID opted out, creating their row if needed.
// It returns ErrOptOutDisabled when opting out is disabled.
func (f *Filter) OptOut(ctx context.Context, gitlabUserID int64, username string) error {
	if !f.allowOptOut {
		return ErrOptOutDisabled
	}

	now := time.Now().UTC()

	return f.setOptOut(ctx, gitlabUserID, username, &now)
}

// OptIn withdraws an earlier opt-out. Activity in between is not counted.
func (f *Filter) OptIn(ctx context.Context, gitlabUserID int64, username string) error {
	return f.setOptOut(ctx, gitlabUserID, username, nil)
}

// Standing is a user's exclusion decision.
type Standing struct {
	// OptedOutAt is when the user opted out, or nil.
	OptedOutAt *time.Time
	// Reason is why the user is excluded, or Included.
	Reason Reason
}

// Status reports the recorded decision for gitlabUserID. A user without a
// row is decided by the policy on their ID and username.
func (f *Filter) Status(ctx context.Context, gitlabUserID int64, username string) (Standing, error) {
	user, err := f.load(ctx, gitlabUserID)
	if err != nil {
		return Standing{}, err
	}

	if user == nil {
		return Standing{Reason: f.policy.Decide(Subject{ID: gitlabUserID, Username: username})}, nil
	}

	return Standing{Reason: Reason(user.ExcludedReason), OptedOutAt: user.OptedOutAt}, nil
}

// setOptOut writes optedOutAt and the decision that follows from it.
func (f *Filter) setOptOut(ctx context.Context, gitlabUserID int64, username string, optedOutAt *time.Time) error {
	err := f.conn.WithContext(ctx).Transaction(func(txn *gorm.DB) error {
		user := db.User{GitLabUserID: gitlabUserID, Username: username}

		// Opting in does not create a row for an unknown user.
		query := txn.Where(&db.User{GitLabUserID: gitlabUserID})

		var err error
		if optedOutAt == nil {
			err = query.First(&user).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
		} else {
			err = query.Attrs(&db.User{Username: username}).FirstOrCreate(&user).Error
		}

		if err != nil {
			return fmt.Errorf("failed to resolve user %d: %w", gitlabUserID, err)
		}

		user.OptedOutAt = optedOutAt

		err = txn.Model(&db.User{}).Where("id = ?", user.ID).Updates(map[string]any{
			"opted_out_at":    optedOutAt,
			"excluded_reason": string(f.policy.Decide(subjectOf(&user))),
		}).Error
		if err != nil {
			return fmt.Errorf("failed to record opt-out for user %d: %w", gitlabUserID, err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to change opt-out for user %d: %w", gitlabUserID, err)
	}

	return nil
}
