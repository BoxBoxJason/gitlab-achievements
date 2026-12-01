package bootstrap

import (
	"context"
	"fmt"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// heldAwards is what GitLab holds for one user, fetched at most once and
// only when needed. A lookup failure is remembered. GitLab lists holdings by
// username, so every listed record is checked against gitlabUserID.
type heldAwards struct {
	write         achievementWriter
	err           error
	byAchievement map[int64]*gitlab.UserAchievement
	byID          map[int64]*gitlab.UserAchievement
	username      string
	gitlabUserID  int64
	loaded        bool
}

// find returns the award GitLab already holds for this user against
// achievementID, or nil when it holds none.
func (h *heldAwards) find(ctx context.Context, achievementID int64) (*gitlab.UserAchievement, error) {
	err := h.load(ctx)
	if err != nil {
		return nil, err
	}

	return h.byAchievement[achievementID], nil
}

// load fetches every achievement GitLab holds for the user, including
// hidden ones and excluding revoked ones. It fails when the listing holds a
// record of another GitLab user.
func (h *heldAwards) load(ctx context.Context) error {
	if h.loaded {
		return h.err
	}

	h.loaded = true
	h.byAchievement = make(map[int64]*gitlab.UserAchievement)
	h.byID = make(map[int64]*gitlab.UserAchievement)

	includeHidden := true
	opt := &gitlab.ListUserAchievementsOptions{IncludeHidden: &includeHidden}

	for userAchievement, err := range h.write.ListUserAchievements(h.username, opt, gitlab.WithContext(ctx)) {
		if err != nil {
			h.fail(fmt.Errorf("failed to list achievements held by %q: %w", h.username, err))

			return h.err
		}

		if userAchievement.UserID != h.gitlabUserID {
			h.fail(fmt.Errorf("username %q now belongs to GitLab user %d, not %d", h.username, userAchievement.UserID, h.gitlabUserID))

			return h.err
		}

		if userAchievement.RevokedAt != nil {
			continue
		}

		h.byAchievement[userAchievement.AchievementID] = userAchievement
		h.byID[userAchievement.ID] = userAchievement
	}

	return nil
}

// fail remembers a lookup failure and forgets anything listed before it, so
// nothing is matched against a partial or untrustworthy listing.
func (h *heldAwards) fail(err error) {
	h.err = err
	h.byAchievement = map[int64]*gitlab.UserAchievement{}
	h.byID = map[int64]*gitlab.UserAchievement{}
}

// holds reports whether GitLab lists userAchievementID as a live award of
// this user.
func (h *heldAwards) holds(ctx context.Context, userAchievementID int64) (bool, error) {
	err := h.load(ctx)
	if err != nil {
		return false, err
	}

	return h.byID[userAchievementID] != nil, nil
}

// award delivers one award to GitLab and records it as held.
func (h *heldAwards) award(ctx context.Context, award *db.Award) (*gitlab.UserAchievement, error) {
	achievementID := award.AchievementDefinition.GitLabAchievementID

	delivered, err := h.write.AwardAchievement(achievementID, award.User.GitLabUserID, nil, gitlab.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("failed to award achievement %d to %q: %w", achievementID, h.username, err)
	}

	if h.byAchievement != nil {
		h.byAchievement[achievementID] = delivered
		h.byID[delivered.ID] = delivered
	}

	return delivered, nil
}

// revoke withdraws one award on GitLab and forgets it, so nothing later in
// the pass matches an award that is no longer actionable.
func (h *heldAwards) revoke(ctx context.Context, userAchievementID int64) error {
	revoked, err := h.write.RevokeAchievement(userAchievementID, gitlab.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("failed to revoke award %d held by %q: %w", userAchievementID, h.username, err)
	}

	if h.byAchievement != nil {
		delete(h.byAchievement, revoked.AchievementID)
		delete(h.byID, userAchievementID)
	}

	return nil
}
