package engine

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/exclusion"
)

// errActorExcluded aborts an evaluation whose actor became excluded after
// the filter let the activity through.
var errActorExcluded = errors.New("actor is excluded from achievements")

// recordProcessed inserts the event's dedup key into the processed-event
// log, reporting whether it was new. Concurrent inserts of the same key fail
// on the unique index on event_id.
func recordProcessed(txn *gorm.DB, event *activity.Event) (bool, error) {
	var seen int64

	err := txn.Model(&db.ProcessedEvent{}).Where("event_id = ?", event.DedupKey).Count(&seen).Error
	if err != nil {
		return false, fmt.Errorf("failed to check whether event %q was already processed: %w", event.DedupKey, err)
	}

	if seen > 0 {
		return false, nil
	}

	record := db.ProcessedEvent{
		EventID:     event.DedupKey,
		EventType:   string(event.Kind),
		ProcessedAt: time.Now().UTC(),
	}

	err = txn.Create(&record).Error
	if err != nil {
		return false, fmt.Errorf("failed to record event %q as processed: %w", event.DedupKey, err)
	}

	return true, nil
}

// upsertUser returns the local row for the event's actor, creating it if
// needed and updating its username and avatar when the event carries new
// non-empty values.
func upsertUser(txn *gorm.DB, event *activity.Event) (*db.User, error) {
	user := db.User{GitLabUserID: event.ActorID, Username: event.ActorUsername, AvatarURL: event.ActorAvatarURL}

	err := txn.Where(&db.User{GitLabUserID: event.ActorID}).
		Attrs(&db.User{Username: event.ActorUsername, AvatarURL: event.ActorAvatarURL}).
		FirstOrCreate(&user).Error
	if err != nil {
		return nil, fmt.Errorf("failed to resolve user %d: %w", event.ActorID, err)
	}

	updates := map[string]any{}

	if event.ActorUsername != "" && user.Username != event.ActorUsername {
		user.Username = event.ActorUsername
		updates["username"] = event.ActorUsername
	}

	if event.ActorAvatarURL != "" && user.AvatarURL != event.ActorAvatarURL {
		user.AvatarURL = event.ActorAvatarURL
		updates["avatar_url"] = event.ActorAvatarURL
	}

	if len(updates) > 0 {
		err = txn.Model(&user).Updates(updates).Error
		if err != nil {
			return nil, fmt.Errorf("failed to update profile for user %d: %w", event.ActorID, err)
		}
	}

	return &user, nil
}

// claimParticipant confirms inside the transaction that the user is still
// included, and locks their row until the transaction ends. It returns
// errActorExcluded otherwise.
func claimParticipant(txn *gorm.DB, user *db.User) error {
	result := txn.Model(&db.User{}).
		Where("id = ? AND excluded_reason = ?", user.ID, string(exclusion.Included)).
		Update("updated_at", time.Now().UTC())
	if result.Error != nil {
		return fmt.Errorf("failed to confirm user %d takes part: %w", user.GitLabUserID, result.Error)
	}

	if result.RowsAffected == 0 {
		return errActorExcluded
	}

	return nil
}

// incrementCounter adds weight to a user's total for criteriaKey and returns
// the new total.
func incrementCounter(txn *gorm.DB, userID int64, criteriaKey string, weight int64) (int64, error) {
	counter := db.ProgressCounter{UserID: userID, CriteriaKey: criteriaKey}

	err := txn.Where(&db.ProgressCounter{UserID: userID, CriteriaKey: criteriaKey}).
		FirstOrCreate(&counter).Error
	if err != nil {
		return 0, fmt.Errorf("failed to resolve %q counter for user %d: %w", criteriaKey, userID, err)
	}

	counter.Count += weight

	err = txn.Model(&counter).Update("count", counter.Count).Error
	if err != nil {
		return 0, fmt.Errorf("failed to increment %q counter for user %d: %w", criteriaKey, userID, err)
	}

	return counter.Count, nil
}

// setCounter overwrites a user's total for a set-derived criteria.
func setCounter(txn *gorm.DB, userID int64, criteriaKey string, value int64) error {
	counter := db.ProgressCounter{UserID: userID, CriteriaKey: criteriaKey}

	err := txn.Where(&db.ProgressCounter{UserID: userID, CriteriaKey: criteriaKey}).
		FirstOrCreate(&counter).Error
	if err != nil {
		return fmt.Errorf("failed to resolve %q counter for user %d: %w", criteriaKey, userID, err)
	}

	if counter.Count == value {
		return nil
	}

	err = txn.Model(&counter).Update("count", value).Error
	if err != nil {
		return fmt.Errorf("failed to set %q counter for user %d: %w", criteriaKey, userID, err)
	}

	return nil
}

// awardReachedTiers records a pending award for every criteriaKey tier whose
// threshold count reaches and that the user does not hold yet. It returns
// how many awards were recorded.
func awardReachedTiers(txn *gorm.DB, userID int64, criteriaKey string, count int64, occurredAt time.Time) (int, error) {
	var definitions []db.AchievementDefinition

	err := txn.Where("criteria_key = ? AND threshold <= ?", criteriaKey, count).Find(&definitions).Error
	if err != nil {
		return 0, fmt.Errorf("failed to load %q achievement definitions: %w", criteriaKey, err)
	}

	var awarded int

	for i := range definitions {
		definitionID := definitions[i].ID

		var held int64

		err = txn.Model(&db.Award{}).
			Where("user_id = ? AND achievement_definition_id = ?", userID, definitionID).
			Count(&held).Error
		if err != nil {
			return awarded, fmt.Errorf("failed to check award %d for user %d: %w", definitionID, userID, err)
		}

		if held > 0 {
			continue
		}

		// Stored in UTC so awarded_at compares correctly on SQLite, which
		// stores times as text.
		err = txn.Create(&db.Award{
			UserID:                  userID,
			AchievementDefinitionID: definitionID,
			Status:                  db.AwardStatusPending,
			AwardedAt:               occurredAt.UTC(),
		}).Error
		if err != nil {
			return awarded, fmt.Errorf("failed to record award %d for user %d: %w", definitionID, userID, err)
		}

		awarded++
	}

	return awarded, nil
}
