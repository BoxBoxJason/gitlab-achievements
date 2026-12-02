package bootstrap

import (
	"errors"
	"fmt"
	"iter"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"gorm.io/gorm"

	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

type fakeAchievementWriter struct {
	listAwardsErr   error
	updateErr       error
	createErr       error
	awardErr        error
	listErr         error
	revokeErr       error
	gitlabUserIDs   map[string]int64
	deleteErrs      map[int64]error
	userAwards      map[int64][]*gitlab.UserAchievement
	achievements    map[int64]*gitlab.Achievement
	awardCalls      int
	listCalls       int
	deleteCalls     int
	revokeCalls     int
	listAwardsCalls int
	avatarUploads   int
	nextID          int64
	nextUserAwardID int64
	updateCalls     int
}

func (f *fakeAchievementWriter) CreateAchievement(_ int64, opt *gitlab.CreateAchievementOptions, _ ...gitlab.RequestOptionFunc) (*gitlab.Achievement, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}

	f.nextID++

	name := ""
	if opt.Name != nil {
		name = *opt.Name
	}

	description := ""
	if opt.Description != nil {
		description = *opt.Description
	}

	achievement := &gitlab.Achievement{
		ID:          f.nextID,
		Name:        name,
		Description: &description,
		AvatarURL:   f.simulateAvatarUpload(opt.Avatar),
	}

	if f.achievements == nil {
		f.achievements = make(map[int64]*gitlab.Achievement)
	}

	f.achievements[achievement.ID] = achievement

	return achievement, nil
}

func (f *fakeAchievementWriter) UpdateAchievement(achievementID int64, opt *gitlab.UpdateAchievementOptions, _ ...gitlab.RequestOptionFunc) (*gitlab.Achievement, error) {
	f.updateCalls++

	if f.updateErr != nil {
		return nil, f.updateErr
	}

	if existing, ok := f.achievements[achievementID]; ok {
		existing.Name = *opt.Name
		existing.Description = opt.Description

		if avatarURL := f.simulateAvatarUpload(opt.Avatar); avatarURL != nil {
			existing.AvatarURL = avatarURL
		}
	}

	return &gitlab.Achievement{ID: achievementID, Name: *opt.Name}, nil
}

// DeleteAchievement removes an achievement and its awards, and answers
// ErrNotFound for an unknown ID.
func (f *fakeAchievementWriter) DeleteAchievement(achievementID int64, _ ...gitlab.RequestOptionFunc) (*gitlab.Achievement, error) {
	f.deleteCalls++

	if err := f.deleteErrs[achievementID]; err != nil {
		return nil, err
	}

	achievement, held := f.achievements[achievementID]
	if !held {
		return nil, gitlab.ErrNotFound
	}

	delete(f.achievements, achievementID)

	for userID, awards := range f.userAwards {
		kept := awards[:0]

		for _, award := range awards {
			if award.AchievementID != achievementID {
				kept = append(kept, award)
			}
		}

		f.userAwards[userID] = kept
	}

	return achievement, nil
}

func (f *fakeAchievementWriter) AwardAchievement(achievementID, userID int64, _ *gitlab.AwardAchievementOptions, _ ...gitlab.RequestOptionFunc) (*gitlab.UserAchievement, error) {
	f.awardCalls++

	if f.awardErr != nil {
		return nil, f.awardErr
	}

	return f.grantAward(achievementID, userID), nil
}

func (f *fakeAchievementWriter) RevokeAchievement(userAchievementID int64, _ ...gitlab.RequestOptionFunc) (*gitlab.UserAchievement, error) {
	f.revokeCalls++

	if f.revokeErr != nil {
		return nil, f.revokeErr
	}

	for _, awards := range f.userAwards {
		for _, award := range awards {
			if award.ID != userAchievementID {
				continue
			}

			if award.RevokedAt != nil {
				return nil, errors.New("this achievement has already been revoked")
			}

			revokedAt := time.Now()
			award.RevokedAt = &revokedAt

			return award, nil
		}
	}

	return nil, errors.New("404 not found")
}

func (f *fakeAchievementWriter) ListUserAchievements(username string, opt *gitlab.ListUserAchievementsOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.UserAchievement, error] {
	f.listAwardsCalls++

	return func(yield func(*gitlab.UserAchievement, error) bool) {
		if f.listAwardsErr != nil {
			yield(nil, f.listAwardsErr)

			return
		}

		includeHidden := opt != nil && opt.IncludeHidden != nil && *opt.IncludeHidden

		for _, award := range f.userAwards[f.gitlabUserIDs[username]] {
			if !award.ShowOnProfile && !includeHidden {
				continue
			}

			if !yield(award, nil) {
				return
			}
		}
	}
}

func (f *fakeAchievementWriter) ListAchievements(_ string, _ *gitlab.ListAchievementsOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Achievement, error] {
	f.listCalls++

	return func(yield func(*gitlab.Achievement, error) bool) {
		if f.listErr != nil {
			yield(nil, f.listErr)

			return
		}

		for _, achievement := range f.achievements {
			if !yield(achievement, nil) {
				return
			}
		}
	}
}

// grantAward appends an award to what GitLab holds for a user, exactly as
// achievementsAward does: a fresh record every call, unaccepted.
func (f *fakeAchievementWriter) grantAward(achievementID, userID int64) *gitlab.UserAchievement {
	f.nextUserAwardID++

	awarded := &gitlab.UserAchievement{
		ID:            f.nextUserAwardID,
		AchievementID: achievementID,
		UserID:        userID,
		ShowOnProfile: false,
	}

	if f.userAwards == nil {
		f.userAwards = make(map[int64][]*gitlab.UserAchievement)
	}

	f.userAwards[userID] = append(f.userAwards[userID], awarded)

	return awarded
}

// simulateAvatarUpload records an avatar upload and returns a synthesized
// avatar URL.
func (f *fakeAchievementWriter) simulateAvatarUpload(upload *gitlab.GraphQLUpload) *string {
	if upload == nil {
		return nil
	}

	f.avatarUploads++

	url := fmt.Sprintf("https://gitlab.example.com/uploads/avatar-%d.png", f.avatarUploads)

	return &url
}

func testConn(t *testing.T) *gorm.DB {
	t.Helper()

	conn, err := appdb.Open("sqlite://:memory:")
	if err != nil {
		t.Fatalf("failed to open in-memory test database: %v", err)
	}

	if err = appdb.Migrate(conn); err != nil {
		t.Fatalf("failed to migrate test database: %v", err)
	}

	return conn
}
