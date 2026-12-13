package bootstrap

import (
	"errors"
	"fmt"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// awardStatusColumn is the awards column every delivery transition sets.
const awardStatusColumn = "status"

// errAwardMoved reports that an award row changed between this pass
// reading it and writing it back, so the write was skipped.
var errAwardMoved = errors.New("award changed under this pass")

// transitionAward applies updates to award only if its row still holds the
// status and GitLab ID this pass read, and returns errAwardMoved otherwise.
//
// Proof: AWARD-4 in _proofs/Proofs/Bootstrap/Awards.lean.
func transitionAward(conn *gorm.DB, award *db.Award, updates map[string]any) error {
	result := conn.Model(award).
		Where("status = ? AND git_lab_user_achievement_id = ?", award.Status, award.GitLabUserAchievementID).
		Updates(updates)
	if result.Error != nil {
		return result.Error
	}

	if result.RowsAffected == 0 {
		zap.L().Warn("award changed while this pass was delivering it, leaving it for the next pass",
			zap.String("username", award.User.Username),
			zap.Int64("award_id", award.ID),
		)

		return errAwardMoved
	}

	return nil
}

// recordAwardDelivered records the award's GitLab ID and whether its
// recipient shows it on their profile. It returns errAwardMoved, recording
// nothing, when the row changed since this pass read it.
func recordAwardDelivered(conn *gorm.DB, award *db.Award, delivered *gitlab.UserAchievement, report *AwardsReport) error {
	err := transitionAward(conn, award, map[string]any{
		awardStatusColumn:             db.AwardStatusAccepted,
		"git_lab_user_achievement_id": delivered.ID,
		"shown_on_profile":            delivered.ShowOnProfile,
	})
	if errors.Is(err, errAwardMoved) {
		return err
	}

	if err != nil {
		return fmt.Errorf("failed to persist delivered award %d: %w", award.ID, err)
	}

	report.Confirmed++

	return nil
}

// recordAwardFailure marks an award as failed and logs cause. Only a
// database error is returned.
func recordAwardFailure(conn *gorm.DB, award *db.Award, report *AwardsReport, cause error) error {
	zap.L().Warn("gitlab refused an award, leaving it for the next pass",
		zap.String("username", award.User.Username),
		zap.String("achievement", award.AchievementDefinition.Name),
		zap.Int64("award_id", award.ID),
		zap.Int64("gitlab_achievement_id", award.AchievementDefinition.GitLabAchievementID),
		zap.Error(cause),
	)

	err := transitionAward(conn, award, map[string]any{awardStatusColumn: db.AwardStatusFailed})
	if errors.Is(err, errAwardMoved) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("failed to persist award %d status: %w", award.ID, err)
	}

	report.Failed++

	return nil
}
