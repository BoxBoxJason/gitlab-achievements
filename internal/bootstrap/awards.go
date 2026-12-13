package bootstrap

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
)

// awardsLeaseOptions is how ReconcileAwards waits for the awards lease.
//
//nolint:gochecknoglobals // a test seam, never written outside tests
var awardsLeaseOptions = db.LeaseOptions{}

// AwardsReport summarizes what ReconcileAwards did.
type AwardsReport struct {
	// Confirmed counts awards GitLab now holds for their recipient.
	Confirmed int
	// Failed counts awards GitLab rejected, left for the next pass.
	Failed int
	// Superseded counts tiers withdrawn from GitLab, or never pushed to
	// it, because a higher tier of the same criteria took their place.
	Superseded int
	// Adopted counts delivered awards without a recorded GitLab ID, matched
	// to GitLab's record.
	Adopted int
}

// ReconcileAwards delivers to GitLab, for each participating user, the top
// tier reached in each criteria, and revokes lower tiers GitLab holds. Lower
// tiers stay recorded locally and keep their EXP.
//
// What GitLab holds for a user is read once and matched against, as
// awarding is not idempotent. Failed GitLab calls are recorded and retried
// on the next pass. Passes are serialized by db.AwardsLease and run under
// the lease's context.
// carrying on beside the new holder.
//
// Proof: AWARD-2, AWARD-3 in _proofs/Proofs/Bootstrap/Awards.lean.
func ReconcileAwards(ctx context.Context, write achievementWriter, conn *gorm.DB) (AwardsReport, error) {
	var report AwardsReport

	ctx, release, err := db.AcquireLease(ctx, conn, db.AwardsLease, awardsLeaseOptions)
	if err != nil {
		return report, fmt.Errorf("failed to acquire the awards lease: %w", err)
	}

	defer release()

	// Recorded however the pass ends: a run cut short still delivered, and
	// failed, whatever it got through before stopping.
	defer func() {
		metrics.AwardDeliveries(report.Confirmed, report.Adopted, report.Superseded, report.Failed)
	}()

	userIDs, err := usersWithAwards(conn)
	if err != nil {
		return report, err
	}

	for _, userID := range userIDs {
		err = ctx.Err()
		if err != nil {
			return report, fmt.Errorf("award delivery stopped: %w", err)
		}

		err = reconcileUserAwards(ctx, write, conn, userID, &report)
		if err != nil {
			return report, err
		}
	}

	return report, nil
}

// usersWithAwards lists the participating users holding at least one
// award.
func usersWithAwards(conn *gorm.DB) ([]int64, error) {
	var userIDs []int64

	// Excluded users are left out.
	participating := db.Participating(conn.Model(&db.User{}).Select("id"))

	err := conn.Model(&db.Award{}).
		Where("user_id IN (?)", participating).
		Distinct().
		Pluck("user_id", &userIDs).Error
	if err != nil {
		return nil, fmt.Errorf("failed to load users holding awards: %w", err)
	}

	return userIDs, nil
}

// reconcileUserAwards brings what GitLab holds for one user in line with
// what they have earned: their top tier per criteria and nothing else.
func reconcileUserAwards(ctx context.Context, write achievementWriter, conn *gorm.DB, userID int64, report *AwardsReport) error {
	var awards []db.Award

	err := conn.
		Preload("User").
		Preload("AchievementDefinition").
		Where("user_id = ?", userID).
		Find(&awards).Error
	if err != nil {
		return fmt.Errorf("failed to load awards for user %d: %w", userID, err)
	}

	if len(awards) == 0 {
		return nil
	}

	top := topTiers(awards)
	held := &heldAwards{
		write:        write,
		username:     awards[0].User.Username,
		gitlabUserID: awards[0].User.GitLabUserID,
	}

	for index := range awards {
		award := &awards[index]

		definition := award.AchievementDefinition
		if definition.Tier == top[definition.CriteriaKey] {
			err = deliverAward(ctx, conn, held, award, report)
		} else {
			err = supersedeAward(ctx, conn, held, award, report)
		}

		if err != nil {
			return err
		}
	}

	return nil
}

// topTiers reports the highest tier a user has earned in each criteria,
// whatever the awards' delivery status.
//
// Proof: AWARD-1 in _proofs/Proofs/Bootstrap/Awards.lean.
func topTiers(awards []db.Award) map[string]int64 {
	top := make(map[string]int64, len(awards))

	for i := range awards {
		definition := &awards[i].AchievementDefinition
		if definition.Tier > top[definition.CriteriaKey] {
			top[definition.CriteriaKey] = definition.Tier
		}
	}

	return top
}

// deliverAward makes sure GitLab holds award and that its GitLab ID is
// recorded. An award delivered without a recorded ID is matched to GitLab's
// record instead of awarded again.
func deliverAward(ctx context.Context, conn *gorm.DB, held *heldAwards, award *db.Award, report *AwardsReport) error {
	if award.Status == db.AwardStatusAccepted && award.GitLabUserAchievementID != 0 {
		return nil
	}

	existing, err := held.find(ctx, award.AchievementDefinition.GitLabAchievementID)
	if err != nil {
		return recordAwardFailure(conn, award, report, err)
	}

	if existing != nil {
		err = recordAwardDelivered(conn, award, existing, report)
		if errors.Is(err, errAwardMoved) {
			return nil
		}

		if err == nil {
			report.Adopted++
		}

		return err
	}

	awarded, awardErr := held.award(ctx, award)
	if awardErr != nil {
		return recordAwardFailure(conn, award, report, awardErr)
	}

	err = recordAwardDelivered(conn, award, awarded, report)
	if !errors.Is(err, errAwardMoved) {
		return err
	}

	// The award was recorded concurrently: revoke the duplicate just
	// made.
	revokeErr := held.revoke(ctx, awarded.ID)
	if revokeErr != nil {
		zap.L().Warn("failed to revoke a duplicate award, it stays on GitLab untracked",
			zap.String("username", award.User.Username),
			zap.Int64("gitlab_user_achievement_id", awarded.ID),
			zap.Error(revokeErr),
		)
	}

	return nil
}

// supersedeAward revokes a tier GitLab holds now that its recipient holds a
// higher one, and marks it superseded. A tier GitLab does not hold is marked
// superseded without a call. Already-superseded tiers are skipped. A
// recorded ID is only revoked while the user's listing still shows it.
func supersedeAward(ctx context.Context, conn *gorm.DB, held *heldAwards, award *db.Award, report *AwardsReport) error {
	if award.Status == db.AwardStatusSuperseded {
		return nil
	}

	live, err := heldUnderAward(ctx, held, award)
	if err != nil {
		return recordAwardFailure(conn, award, report, err)
	}

	if live != 0 {
		err = held.revoke(ctx, live)
		if err != nil {
			return recordAwardFailure(conn, award, report, err)
		}
	}

	err = transitionAward(conn, award, map[string]any{
		awardStatusColumn:  db.AwardStatusSuperseded,
		"shown_on_profile": false,
	})
	if errors.Is(err, errAwardMoved) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("failed to persist superseded award %d: %w", award.ID, err)
	}

	report.Superseded++

	return nil
}

// heldUnderAward returns the ID of the live GitLab award a tier stands for,
// or 0 when GitLab holds none for this user. A recorded ID must appear in
// the user's listing; a tier without one is matched by achievement.
func heldUnderAward(ctx context.Context, held *heldAwards, award *db.Award) (int64, error) {
	if award.GitLabUserAchievementID != 0 {
		live, err := held.holds(ctx, award.GitLabUserAchievementID)
		if err != nil || !live {
			return 0, err
		}

		return award.GitLabUserAchievementID, nil
	}

	existing, err := held.find(ctx, award.AchievementDefinition.GitLabAchievementID)
	if err != nil || existing == nil {
		return 0, err
	}

	return existing.ID, nil
}
