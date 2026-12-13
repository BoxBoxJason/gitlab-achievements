package exclusion

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// record persists a decision made by Check. A row is only created for an
// unknown user when they are excluded or were checked against GitLab.
func (f *Filter) record(ctx context.Context, user *db.User, subject Subject, reason Reason, checkedAt *time.Time) error {
	if user == nil {
		if reason == Included && checkedAt == nil {
			return nil
		}

		var row db.User

		err := f.conn.WithContext(ctx).
			Where(&db.User{GitLabUserID: subject.ID}).
			Attrs(&db.User{
				Username:       subject.Username,
				ExcludedReason: string(reason),
				IsBot:          subject.IsBot,
				BotCheckedAt:   checkedAt,
			}).
			FirstOrCreate(&row).Error
		if err != nil {
			return fmt.Errorf("failed to record exclusion for user %d: %w", subject.ID, err)
		}

		// The row may have been created concurrently, in which case Attrs
		// was not applied.
		user = &row
	}

	if Reason(user.ExcludedReason) != reason {
		err := f.setReason(ctx, user.ID, reason)
		if err != nil {
			return err
		}
	}

	updates := botUpdates(user, subject, checkedAt)
	if len(updates) == 0 {
		return nil
	}

	err := f.conn.WithContext(ctx).Model(&db.User{}).Where("id = ?", user.ID).Updates(updates).Error
	if err != nil {
		return fmt.Errorf("failed to record the bot check of user %d: %w", subject.ID, err)
	}

	return nil
}

// botUpdates lists the columns of user's row a bot lookup changes.
func botUpdates(user *db.User, subject Subject, checkedAt *time.Time) map[string]any {
	if checkedAt == nil || (user.BotCheckedAt != nil && user.IsBot == subject.IsBot) {
		return nil
	}

	return map[string]any{"is_bot": subject.IsBot, "bot_checked_at": checkedAt}
}

// setReason writes one user's decision. It writes nothing when the row's
// opt-out no longer matches the decision.
//
// Proof: EXCL-3 in _proofs/Proofs/Exclusion/Policy.lean.
func (f *Filter) setReason(ctx context.Context, userID int64, reason Reason) error {
	optOut := "opted_out_at IS NULL"
	if reason == OptedOut {
		optOut = "opted_out_at IS NOT NULL"
	}

	err := f.conn.WithContext(ctx).Model(&db.User{}).Where("id = ?", userID).Where(optOut).
		Update("excluded_reason", string(reason)).Error
	if err != nil {
		return fmt.Errorf("failed to record exclusion for user %d: %w", userID, err)
	}

	return nil
}

// load returns the row for gitlabUserID, or nil if there is none.
func (f *Filter) load(ctx context.Context, gitlabUserID int64) (*db.User, error) {
	var user db.User

	err := f.conn.WithContext(ctx).Where(&db.User{GitLabUserID: gitlabUserID}).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil //nolint:nilnil // a miss is not an error here
	}

	if err != nil {
		return nil, fmt.Errorf("failed to load user %d: %w", gitlabUserID, err)
	}

	return &user, nil
}

// eachUser calls visit for every user query matches, in ID order, loading
// them in batches.
func eachUser(ctx context.Context, query *gorm.DB, visit func(*db.User) error) error {
	var lastID int64

	for {
		var batch []db.User

		err := query.Session(&gorm.Session{}).
			Where("id > ?", lastID).
			Order("id ASC").
			Limit(userBatchSize).
			Find(&batch).Error
		if err != nil {
			return fmt.Errorf("failed to load users: %w", err)
		}

		for index := range batch {
			if ctx.Err() != nil {
				return ctx.Err() //nolint:wrapcheck // cancellation is reported as is
			}

			err = visit(&batch[index])
			if err != nil {
				return err
			}
		}

		if len(batch) < userBatchSize {
			return nil
		}

		lastID = batch[len(batch)-1].ID
	}
}

// subjectOf describes a stored user to the policy.
func subjectOf(user *db.User) Subject {
	return Subject{
		ID:       user.GitLabUserID,
		Username: user.Username,
		IsBot:    user.IsBot,
		OptedOut: user.OptedOutAt != nil,
	}
}
