package bootstrap

import (
	"bytes"
	"context"
	"fmt"
	"iter"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// achievementWriter is the subset of gitlabclient.WriteClient achievement
// synchronization and awarding needs.
type achievementWriter interface {
	CreateAchievement(namespaceID int64, opt *gitlab.CreateAchievementOptions, options ...gitlab.RequestOptionFunc) (*gitlab.Achievement, error)
	UpdateAchievement(achievementID int64, opt *gitlab.UpdateAchievementOptions, options ...gitlab.RequestOptionFunc) (*gitlab.Achievement, error)
	AwardAchievement(achievementID, userID int64, opt *gitlab.AwardAchievementOptions, options ...gitlab.RequestOptionFunc) (*gitlab.UserAchievement, error)
	RevokeAchievement(userAchievementID int64, options ...gitlab.RequestOptionFunc) (*gitlab.UserAchievement, error)
	ListAchievements(fullPath string, opt *gitlab.ListAchievementsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Achievement, error]
	ListUserAchievements(username string, opt *gitlab.ListUserAchievementsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.UserAchievement, error]
}

// AchievementsReport summarizes what ReconcileAchievements did.
type AchievementsReport struct {
	Created   int
	Updated   int
	Unchanged int
	// Recreated counts achievements deleted on GitLab and created again.
	Recreated int
	// Adopted counts catalog entries bound to an achievement GitLab already
	// held under the entry's name.
	Adopted int
}

func createAchievement(ctx context.Context, write achievementWriter, conn *gorm.DB, namespaceID int64, entry *catalog.Entry) error {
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
		return fmt.Errorf("failed to create achievement %q: %w", entry.Name, err)
	}

	def := db.AchievementDefinition{
		GitLabAchievementID: achievement.ID,
		CriteriaKey:         entry.CriteriaKey,
		Name:                entry.Name,
		Description:         entry.Description,
		AvatarKey:           avatarKey,
		Tier:                entry.Tier,
		Threshold:           entry.Threshold,
		ExpReward:           entry.Exp,
	}

	err = conn.Create(&def).Error
	if err != nil {
		return fmt.Errorf("failed to persist achievement definition %q: %w", entry.Name, err)
	}

	return nil
}

// avatarUpload renders entry's tier badge into an upload, with its catalog
// key. It returns an empty avatarFile when entry has no avatar.
func avatarUpload(entry *catalog.Entry) (avatarFile, error) {
	if !entry.HasAvatar() {
		return avatarFile{}, nil
	}

	avatar, err := entry.Avatar()
	if err != nil {
		return avatarFile{}, fmt.Errorf("failed to render avatar for achievement %q: %w", entry.Name, err)
	}

	upload, err := gitlab.NewGraphQLUpload(bytes.NewReader(avatar.PNG), avatar.FileName, "image/png")
	if err != nil {
		return avatarFile{}, fmt.Errorf("failed to read avatar for achievement %q: %w", entry.Name, err)
	}

	return avatarFile{upload: upload, key: avatar.Key}, nil
}

// avatarFile is an achievement avatar ready to upload, and its catalog key.
type avatarFile struct {
	upload *gitlab.GraphQLUpload
	key    string
}

// achievementDrift tracks which parts of an achievement definition have
// drifted from the catalog and need pushing back to GitLab.
type achievementDrift struct {
	name        bool
	description bool
	avatar      bool
}

func (d achievementDrift) any() bool {
	return d.name || d.description || d.avatar
}

// detectAchievementDrift reports what has to be pushed to GitLab for an
// achievement: Name and Description are compared against live, and the
// avatar is drifted when avatarKey differs from the key the row recorded or
// when the catalog expects an avatar that live lacks. An avatar the catalog
// no longer expects cannot be cleared and is left alone.
func detectAchievementDrift(live *gitlab.Achievement, existing *db.AchievementDefinition, entry *catalog.Entry, avatarKey string) achievementDrift {
	liveDescription := ""
	if live.Description != nil {
		liveDescription = *live.Description
	}

	return achievementDrift{
		name:        live.Name != entry.Name,
		description: liveDescription != entry.Description,
		avatar:      avatarKey != "" && (existing.AvatarKey != avatarKey || live.AvatarURL == nil),
	}
}

// pushAchievementUpdate sends entry's Name and Description to GitLab,
// with an avatar upload when drift.avatar is set.
func pushAchievementUpdate(ctx context.Context, write achievementWriter, achievementID int64, entry *catalog.Entry, drift achievementDrift) error {
	opt := &gitlab.UpdateAchievementOptions{
		Name:        &entry.Name,
		Description: &entry.Description,
	}

	if drift.avatar {
		file, err := avatarUpload(entry)
		if err != nil {
			return err
		}

		avatar := file.upload

		opt.Avatar = avatar
	}

	_, err := write.UpdateAchievement(achievementID, opt, gitlab.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("failed to update achievement %q: %w", entry.Name, err)
	}

	return nil
}

// reconcileAchievement pushes Name, Description and avatar drift to GitLab
// and updates the local row to match entry, including the local-only
// Threshold and EXP. It reports whether the row changed.
func reconcileAchievement(ctx context.Context, write achievementWriter, conn *gorm.DB, live *gitlab.Achievement, existing *db.AchievementDefinition, entry *catalog.Entry) (bool, error) {
	avatarKey, err := entry.AvatarKey()
	if err != nil {
		return false, fmt.Errorf("failed to render avatar for achievement %q: %w", entry.Name, err)
	}

	drift := detectAchievementDrift(live, existing, entry, avatarKey)

	if !drift.any() && rowMirrorsEntry(existing, entry, avatarKey) {
		return false, nil
	}

	if drift.any() {
		err = pushAchievementUpdate(ctx, write, existing.GitLabAchievementID, entry, drift)
		if err != nil {
			return false, err
		}
	}

	existing.Name = entry.Name
	existing.Description = entry.Description
	existing.Threshold = entry.Threshold
	existing.ExpReward = entry.Exp
	existing.AvatarKey = avatarKey

	err = conn.Save(existing).Error
	if err != nil {
		return false, fmt.Errorf("failed to persist updated achievement definition %q: %w", entry.Name, err)
	}

	return true, nil
}

// rowMirrorsEntry reports whether existing already records everything the
// catalog says about entry, avatarKey being entry's avatar key.
func rowMirrorsEntry(existing *db.AchievementDefinition, entry *catalog.Entry, avatarKey string) bool {
	return existing.Name == entry.Name &&
		existing.Description == entry.Description &&
		existing.AvatarKey == avatarKey &&
		existing.Threshold == entry.Threshold &&
		existing.ExpReward == entry.Exp
}
