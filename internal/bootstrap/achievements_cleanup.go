package bootstrap

import (
	"context"
	"fmt"
	"iter"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
	"golang.org/x/time/rate"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	"github.com/boxboxjason/gitlab-achievements/internal/config"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/engine"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// achievementRemover is the subset of gitlabclient.WriteClient achievement
// removal needs.
type achievementRemover interface {
	DeleteAchievement(achievementID int64, options ...gitlab.RequestOptionFunc) (*gitlab.Achievement, error)
	ListAchievements(fullPath string, opt *gitlab.ListAchievementsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Achievement, error]
}

// AchievementCleanupReport summarizes what an achievement removal pass did.
type AchievementCleanupReport struct {
	// Deleted counts achievements removed from the namespace.
	Deleted int
	// AlreadyGone counts achievements this app had recorded but that GitLab
	// no longer has, because somebody deleted them by hand.
	AlreadyGone int
	// Skipped counts achievements the token may not remove. Their rows are
	// kept.
	Skipped int
	// Swept counts the achievements the namespace sweep enumerated, and is
	// zero unless CleanupOptions.Sweep was set.
	Swept int
}

// RemoveAchievements deletes the achievement definitions this app created,
// along with every award of them on GitLab. Rows are dropped as their
// achievements are deleted, so an interrupted run can be resumed.
func RemoveAchievements(
	ctx context.Context,
	write achievementRemover,
	conn *gorm.DB,
	cfg *config.Config,
	opts CleanupOptions,
) (AchievementCleanupReport, error) {
	cleanup := &achievementCleanup{
		write:   write,
		conn:    conn,
		limiter: sweepLimiter(cfg.HookRate),
		dryRun:  opts.DryRun,
	}

	err := cleanup.removeRecorded(ctx)
	if err != nil {
		return AchievementCleanupReport{}, err
	}

	if opts.Sweep {
		err = cleanup.sweepNamespace(ctx, cfg.AchievementsNamespace)
		if err != nil {
			return AchievementCleanupReport{}, err
		}
	}

	return cleanup.report, nil
}

// achievementCleanup carries the state one removal pass threads through its
// work.
type achievementCleanup struct {
	write   achievementRemover
	conn    *gorm.DB
	limiter *rate.Limiter
	report  AchievementCleanupReport
	dryRun  bool
}

// removeRecorded deletes every achievement this app recorded creating.
func (c *achievementCleanup) removeRecorded(ctx context.Context) error {
	var batch []db.AchievementDefinition

	err := c.conn.WithContext(ctx).
		Model(&db.AchievementDefinition{}).
		FindInBatches(&batch, hookPageSize, func(_ *gorm.DB, _ int) error {
			for i := range batch {
				recorded := &batch[i]

				paceErr := paceSweep(ctx, c.limiter)
				if paceErr != nil {
					return paceErr
				}

				removeErr := c.remove(ctx, recorded.GitLabAchievementID, recorded.Name)
				if removeErr != nil {
					return removeErr
				}
			}

			return nil
		}).Error
	if err != nil {
		return fmt.Errorf("failed to remove the recorded achievements: %w", err)
	}

	return nil
}

// sweepNamespace deletes achievements in the namespace that have no
// recorded row but whose name matches a catalog entry.
func (c *achievementCleanup) sweepNamespace(ctx context.Context, namespaceFullPath string) error {
	ours := make(map[string]struct{})
	for _, entry := range catalog.V1() {
		ours[entry.Name] = struct{}{}
	}

	for achievement, err := range c.write.ListAchievements(namespaceFullPath, nil, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list the achievements in %q: %w", namespaceFullPath, err)
		}

		c.report.Swept++

		if _, mine := ours[achievement.Name]; !mine {
			continue
		}

		err = paceSweep(ctx, c.limiter)
		if err != nil {
			return err
		}

		err = c.remove(ctx, achievement.ID, achievement.Name)
		if err != nil {
			return err
		}
	}

	return nil
}

// remove deletes one achievement from GitLab and forgets its row. An
// achievement already gone counts as removed; one the token may not delete
// is skipped with its row kept.
func (c *achievementCleanup) remove(ctx context.Context, achievementID int64, name string) error {
	if c.dryRun {
		c.report.Deleted++

		zap.L().Info("would remove achievement",
			zap.String("achievement", name),
			zap.Int64("gitlab_achievement_id", achievementID),
		)

		return nil
	}

	_, err := c.write.DeleteAchievement(achievementID, gitlab.WithContext(ctx))

	switch {
	case err == nil:
		c.report.Deleted++
	case gitlabclient.IsNotFound(err):
		c.report.AlreadyGone++
	case gitlabclient.IsPermissionError(err):
		zap.L().Warn("leaving behind an achievement this app cannot remove",
			zap.String("achievement", name),
			zap.Int64("gitlab_achievement_id", achievementID),
			zap.Error(err),
		)

		c.report.Skipped++

		return nil
	default:
		return fmt.Errorf("failed to remove achievement %q (%d): %w", name, achievementID, err)
	}

	return c.forget(achievementID)
}

// forget deletes the row of an achievement and its awards, and recomputes the
// EXP total of everyone who held one.
//
// Proof: ENG-EXP-5 in _proofs/Proofs/Engine/Exp.lean.
// Proof: DB-CASCADE-1 in _proofs/Proofs/Db/Cascade.lean.
func (c *achievementCleanup) forget(achievementID int64) error {
	err := c.conn.Transaction(func(txn *gorm.DB) error {
		definition := txn.Model(&db.AchievementDefinition{}).
			Select("id").
			Where("git_lab_achievement_id = ?", achievementID)

		var holders []int64

		err := txn.Model(&db.Award{}).Where("achievement_definition_id IN (?)", definition).Pluck("user_id", &holders).Error
		if err != nil {
			return fmt.Errorf("failed to list who holds it: %w", err)
		}

		err = txn.Where("achievement_definition_id IN (?)", definition).Delete(&db.Award{}).Error
		if err != nil {
			return fmt.Errorf("failed to delete its awards: %w", err)
		}

		err = txn.Where("git_lab_achievement_id = ?", achievementID).Delete(&db.AchievementDefinition{}).Error
		if err != nil {
			return fmt.Errorf("failed to delete its definition: %w", err)
		}

		for _, userID := range holders {
			_, err = engine.RecomputeEXP(txn.Statement.Context, txn, userID)
			if err != nil {
				return fmt.Errorf("failed to recompute a holder's EXP total: %w", err)
			}
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to forget achievement %d: %w", achievementID, err)
	}

	return nil
}
