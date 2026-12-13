package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
)

// AwardReached records an award for every tier a participating user's counter
// already reaches and they do not hold, as after a threshold is lowered. It
// returns how many awards were recorded.
//
// Proof: ENG-AWARD-3 in _proofs/Proofs/Engine/Counting.lean.
func AwardReached(ctx context.Context, conn *gorm.DB) (int, error) {
	conn = conn.WithContext(ctx)

	unheld := conn.Model(&db.AchievementDefinition{}).
		Select("1").
		Where("achievement_definitions.criteria_key = progress_counters.criteria_key").
		Where("achievement_definitions.threshold <= progress_counters.count").
		Where("NOT EXISTS (?)", conn.Model(&db.Award{}).
			Select("1").
			Where("awards.user_id = progress_counters.user_id AND awards.achievement_definition_id = achievement_definitions.id"))

	var due []db.ProgressCounter

	err := conn.Where("user_id IN (?)", db.Participating(conn.Model(&db.User{}).Select("id"))).
		Where("EXISTS (?)", unheld).
		Order("user_id, criteria_key").
		Find(&due).Error
	if err != nil {
		return 0, fmt.Errorf("failed to find reached tiers that are not held: %w", err)
	}

	var total int

	for i := range due {
		awarded, awardErr := awardCounter(conn, &due[i])
		if awardErr != nil {
			return total, awardErr
		}

		total += awarded
	}

	metrics.TiersAwarded(total)

	return total, nil
}

// awardCounter awards what one counter reaches, in one transaction holding
// the user's row.
func awardCounter(conn *gorm.DB, counter *db.ProgressCounter) (int, error) {
	var awarded int

	err := conn.Transaction(func(txn *gorm.DB) error {
		err := claimParticipant(txn, &db.User{ID: counter.UserID})
		if err != nil {
			return err
		}

		awarded, err = awardReachedTiers(txn, counter.UserID, counter.CriteriaKey, counter.Count, time.Now())
		if err != nil {
			return err
		}

		_, err = persistExp(txn, counter.UserID)

		return err
	})
	if errors.Is(err, errActorExcluded) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("failed to award reached %q tiers to user %d: %w", counter.CriteriaKey, counter.UserID, err)
	}

	return awarded, nil
}
