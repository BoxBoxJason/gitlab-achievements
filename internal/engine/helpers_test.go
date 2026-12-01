package engine

import (
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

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

// tier is one seeded achievement definition: what it costs to earn and
// what earning it pays.
type tier struct {
	threshold int64
	exp       int64
}

// seedTiers inserts achievement definitions the way bootstrap would, so the
// engine has tiers to award against.
func seedTiers(t *testing.T, conn *gorm.DB, criteriaKey string, tiers ...tier) []appdb.AchievementDefinition {
	t.Helper()

	definitions := make([]appdb.AchievementDefinition, 0, len(tiers))

	for i, seed := range tiers {
		number := int64(i + 1)
		definition := appdb.AchievementDefinition{
			GitLabAchievementID: int64(len(criteriaKey)*100) + number,
			CriteriaKey:         criteriaKey,
			Name:                criteriaKey,
			Tier:                number,
			Threshold:           seed.threshold,
			ExpReward:           seed.exp,
		}

		if err := conn.Create(&definition).Error; err != nil {
			t.Fatalf("failed to seed achievement definition: %v", err)
		}

		definitions = append(definitions, definition)
	}

	return definitions
}

// seedDefinitions seeds tiers at the given thresholds, each worth what the
// catalog's default EXP curve pays for its index.
func seedDefinitions(t *testing.T, conn *gorm.DB, criteriaKey string, thresholds ...int64) []appdb.AchievementDefinition {
	t.Helper()

	tiers := make([]tier, 0, len(thresholds))
	for i, threshold := range thresholds {
		tiers = append(tiers, tier{threshold: threshold, exp: catalog.StandardInfernalCurve(int64(i))})
	}

	return seedTiers(t, conn, criteriaKey, tiers...)
}

func commitEvent(dedupKey string, count int64) *activity.Event {
	return &activity.Event{
		OccurredAt:    time.Date(2024, time.May, 3, 10, 0, 0, 0, time.UTC),
		Kind:          activity.KindCommit,
		DedupKey:      dedupKey,
		ActorUsername: "alice",
		ActorID:       100,
		ProjectID:     7,
		Count:         count,
	}
}

func counterFor(t *testing.T, conn *gorm.DB, criteriaKey string) int64 {
	t.Helper()

	var counter appdb.ProgressCounter
	if err := conn.Where("criteria_key = ?", criteriaKey).First(&counter).Error; err != nil {
		t.Fatalf("failed to load %q counter: %v", criteriaKey, err)
	}

	return counter.Count
}

func awardCount(t *testing.T, conn *gorm.DB) int64 {
	t.Helper()

	var count int64
	if err := conn.Model(&appdb.Award{}).Count(&count).Error; err != nil {
		t.Fatalf("failed to count awards: %v", err)
	}

	return count
}

// avatarOf returns the only user's stored avatar.
func avatarOf(t *testing.T, conn *gorm.DB) string {
	t.Helper()

	var user appdb.User
	if err := conn.First(&user).Error; err != nil {
		t.Fatalf("failed to load user: %v", err)
	}

	return user.AvatarURL
}
