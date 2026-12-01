package bootstrap

import (
	"context"
	"errors"
	"fmt"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// ReconcileAchievements makes GitLab's achievements in namespaceFullPath
// match the catalog, and the local database match both. Every entry ends
// bound to one GitLab achievement: adopted by name, created, recreated, or
// updated in place. GitLab's state is read with one listing of the
// namespace.
func ReconcileAchievements(ctx context.Context, write achievementWriter, conn *gorm.DB, namespaceID int64, namespaceFullPath string, entries []catalog.Entry) (AchievementsReport, error) {
	var report AchievementsReport

	live, err := listAchievements(ctx, write, namespaceFullPath)
	if err != nil {
		return report, err
	}

	for i := range entries {
		entry := &entries[i]

		entryErr := reconcileEntry(ctx, write, conn, namespaceID, live, entry, &report)
		if entryErr != nil {
			return report, entryErr
		}
	}

	return report, nil
}

// reconcileEntry reconciles a single catalog entry, tallying the outcome
// into report.
func reconcileEntry(ctx context.Context, write achievementWriter, conn *gorm.DB, namespaceID int64, live liveAchievements, entry *catalog.Entry, report *AchievementsReport) error {
	var existing db.AchievementDefinition

	lookupErr := conn.Where("criteria_key = ? AND tier = ?", entry.CriteriaKey, entry.Tier).First(&existing).Error

	switch {
	case errors.Is(lookupErr, gorm.ErrRecordNotFound):
		return claimAchievement(ctx, write, conn, namespaceID, live, &existing, entry, report)
	case lookupErr != nil:
		return fmt.Errorf("failed to look up achievement definition for %s tier %d: %w", entry.CriteriaKey, entry.Tier, lookupErr)
	default:
		return resyncAchievement(ctx, write, conn, namespaceID, live, &existing, entry, report)
	}
}

// claimAchievement gives entry a GitLab achievement when the database has
// no row for it, adopting one GitLab already holds under the entry's name
// or creating one.
func claimAchievement(ctx context.Context, write achievementWriter, conn *gorm.DB, namespaceID int64, live liveAchievements, existing *db.AchievementDefinition, entry *catalog.Entry, report *AchievementsReport) error {
	adoptable, held := live.byName[entry.Name]
	if !held {
		err := createAchievement(ctx, write, conn, namespaceID, entry)
		if err != nil {
			return err
		}

		report.Created++

		return nil
	}

	err := adoptAchievement(ctx, write, conn, adoptable, existing, entry)
	if err != nil {
		return err
	}

	report.Adopted++

	return nil
}

// resyncAchievement brings the achievement an existing row points at in
// line with entry. When it is gone from GitLab, one held under the entry's
// name is adopted, or a new one is created.
func resyncAchievement(ctx context.Context, write achievementWriter, conn *gorm.DB, namespaceID int64, live liveAchievements, existing *db.AchievementDefinition, entry *catalog.Entry, report *AchievementsReport) error {
	recorded, stillExists := live.byID[existing.GitLabAchievementID]
	if stillExists {
		changed, err := reconcileAchievement(ctx, write, conn, recorded, existing, entry)
		if err != nil {
			return err
		}

		if changed {
			report.Updated++
		} else {
			report.Unchanged++
		}

		return nil
	}

	adoptable, held := live.byName[entry.Name]
	if held {
		err := adoptAchievement(ctx, write, conn, adoptable, existing, entry)
		if err != nil {
			return err
		}

		report.Adopted++

		return nil
	}

	err := recreateAchievement(ctx, write, conn, namespaceID, existing, entry)
	if err != nil {
		return err
	}

	report.Recreated++

	return nil
}

// adoptAchievement binds existing to the achievement GitLab holds for
// entry, recording live's fields, then reconciles it. existing is either a
// new row or one with a stale ID.
func adoptAchievement(ctx context.Context, write achievementWriter, conn *gorm.DB, live *gitlab.Achievement, existing *db.AchievementDefinition, entry *catalog.Entry) error {
	description := ""
	if live.Description != nil {
		description = *live.Description
	}

	// A live avatar is assumed to be the entry's; without one no key is
	// recorded, so the avatar reads as drifted.
	avatarKey := ""

	if live.AvatarURL != nil {
		key, err := entry.AvatarKey()
		if err != nil {
			return fmt.Errorf("failed to render avatar for achievement %q: %w", entry.Name, err)
		}

		avatarKey = key
	}

	existing.GitLabAchievementID = live.ID
	existing.CriteriaKey = entry.CriteriaKey
	existing.Tier = entry.Tier
	existing.Threshold = entry.Threshold
	existing.ExpReward = entry.Exp
	existing.Name = live.Name
	existing.Description = description
	existing.AvatarKey = avatarKey

	err := conn.Save(existing).Error
	if err != nil {
		return fmt.Errorf("failed to persist adopted achievement definition %q: %w", entry.Name, err)
	}

	_, err = reconcileAchievement(ctx, write, conn, live, existing, entry)
	if err != nil {
		return err
	}

	return nil
}

// liveAchievements is what GitLab currently holds for the achievements
// namespace, indexed both of the ways a catalog entry can be matched to it.
type liveAchievements struct {
	// byID answers "is the achievement this row recorded still there, and
	// what does it say now".
	byID map[int64]*gitlab.Achievement
	// byName maps achievement names to GitLab's achievements.
	byName map[string]*gitlab.Achievement
}

// listAchievements fetches every achievement in namespaceFullPath.
func listAchievements(ctx context.Context, write achievementWriter, namespaceFullPath string) (liveAchievements, error) {
	live := liveAchievements{
		byID:   make(map[int64]*gitlab.Achievement),
		byName: make(map[string]*gitlab.Achievement),
	}

	for achievement, err := range write.ListAchievements(namespaceFullPath, nil, gitlab.WithContext(ctx)) {
		if err != nil {
			return liveAchievements{}, fmt.Errorf("failed to list existing achievements in %q: %w", namespaceFullPath, err)
		}

		live.byID[achievement.ID] = achievement
		live.byName[achievement.Name] = achievement
	}

	return live, nil
}

// recreateAchievement creates a new GitLab achievement for entry and
// updates existing's row with the new ID.
func recreateAchievement(ctx context.Context, write achievementWriter, conn *gorm.DB, namespaceID int64, existing *db.AchievementDefinition, entry *catalog.Entry) error {
	file, err := avatarUpload(entry)
	if err != nil {
		return err
	}

	avatar, avatarKey := file.upload, file.key

	achievement, err := write.CreateAchievement(namespaceID, &gitlab.CreateAchievementOptions{
		Name:        &entry.Name,
		Description: &entry.Description,
		Avatar:      avatar,
	}, gitlab.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("failed to recreate deleted achievement %q: %w", entry.Name, err)
	}

	existing.GitLabAchievementID = achievement.ID
	existing.Name = entry.Name
	existing.Description = entry.Description
	existing.Threshold = entry.Threshold
	existing.ExpReward = entry.Exp
	existing.AvatarKey = avatarKey

	err = conn.Save(existing).Error
	if err != nil {
		return fmt.Errorf("failed to persist recreated achievement definition %q: %w", entry.Name, err)
	}

	return nil
}
