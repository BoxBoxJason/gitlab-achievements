package engine

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// expSumExpression totals a set of tiers' EXP rewards.
const expSumExpression = "COALESCE(SUM(exp_reward), 0)"

// heldExp builds the query totalling the EXP rewards of every tier a user
// holds, whatever the delivery status of the award.
func heldExp(txn *gorm.DB, userID int64) *gorm.DB {
	held := txn.Model(&db.Award{}).
		Select("achievement_definition_id").
		Where(&db.Award{UserID: userID})

	return txn.Model(&db.AchievementDefinition{}).
		Select(expSumExpression).
		Where("id IN (?)", held)
}

// earnedExp returns a user's EXP total computed from their awards.
func earnedExp(txn *gorm.DB, userID int64) (int64, error) {
	var total int64

	err := heldExp(txn, userID).Scan(&total).Error
	if err != nil {
		return 0, fmt.Errorf("failed to total EXP for user %d: %w", userID, err)
	}

	return total, nil
}

// persistExp stores a user's EXP total computed from their awards, as a
// subquery of the UPDATE, and returns it.
//
// Proof: ENG-EXP-1 in _proofs/Proofs/Engine/Exp.lean.
func persistExp(txn *gorm.DB, userID int64) (int64, error) {
	err := txn.Model(&db.User{}).
		Where(&db.User{ID: userID}).
		Update("exp_total", heldExp(txn, userID)).Error
	if err != nil {
		return 0, fmt.Errorf("failed to persist EXP total for user %d: %w", userID, err)
	}

	var total int64

	err = txn.Model(&db.User{}).Where(&db.User{ID: userID}).Select("exp_total").Scan(&total).Error
	if err != nil {
		return 0, fmt.Errorf("failed to read back EXP total for user %d: %w", userID, err)
	}

	return total, nil
}

// RecomputeEXP recomputes and stores one user's EXP total from the awards
// they hold, and returns it. userID is the local db.User ID.
func RecomputeEXP(ctx context.Context, conn *gorm.DB, userID int64) (int64, error) {
	return persistExp(conn.WithContext(ctx), userID)
}

// RecomputeAll recomputes every user's EXP total from the awards they hold
// and returns how many stored totals were corrected.
func RecomputeAll(ctx context.Context, conn *gorm.DB) (int, error) {
	txn := conn.WithContext(ctx)

	var users []db.User

	err := txn.Find(&users).Error
	if err != nil {
		return 0, fmt.Errorf("failed to load users for EXP recomputation: %w", err)
	}

	var corrected int

	for i := range users {
		user := &users[i]

		total, earnedErr := earnedExp(txn, user.ID)
		if earnedErr != nil {
			return corrected, earnedErr
		}

		if user.ExpTotal == total {
			continue
		}

		_, err = persistExp(txn, user.ID)
		if err != nil {
			return corrected, err
		}

		corrected++
	}

	return corrected, nil
}
