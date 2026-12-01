package bootstrap

import (
	"testing"

	"gorm.io/gorm"

	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

// seedUser creates a local user row and tells write which GitLab user ID
// that username answers to, so awards the fake "already holds" can be
// listed back for them.
func seedUser(t *testing.T, conn *gorm.DB, write *fakeAchievementWriter, username string, gitlabUserID int64) appdb.User {
	t.Helper()

	user := appdb.User{Username: username, GitLabUserID: gitlabUserID}
	if err := conn.Create(&user).Error; err != nil {
		t.Fatalf("failed to seed user: %v", err)
	}

	if write.gitlabUserIDs == nil {
		write.gitlabUserIDs = make(map[string]int64)
	}

	write.gitlabUserIDs[username] = gitlabUserID

	return user
}

// seedTier creates the achievement definition for one tier of a criteria.
func seedTier(t *testing.T, conn *gorm.DB, criteriaKey string, tier, gitlabAchievementID int64) appdb.AchievementDefinition {
	t.Helper()

	def := appdb.AchievementDefinition{
		GitLabAchievementID: gitlabAchievementID,
		CriteriaKey:         criteriaKey,
		Tier:                tier,
		Name:                "Committer",
		Threshold:           tier * 10,
	}
	if err := conn.Create(&def).Error; err != nil {
		t.Fatalf("failed to seed achievement definition: %v", err)
	}

	return def
}

func seedAward(t *testing.T, conn *gorm.DB, userID, definitionID int64, status appdb.AwardStatus) appdb.Award {
	t.Helper()

	award := appdb.Award{UserID: userID, AchievementDefinitionID: definitionID, Status: status}
	if err := conn.Create(&award).Error; err != nil {
		t.Fatalf("failed to seed award: %v", err)
	}

	return award
}

func reloadAward(t *testing.T, conn *gorm.DB, id int64) appdb.Award {
	t.Helper()

	var award appdb.Award
	if err := conn.First(&award, id).Error; err != nil {
		t.Fatalf("failed to reload award: %v", err)
	}

	return award
}
