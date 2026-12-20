//proof:target internal/engine

package engine

import (
	"math/rand/v2"
	"strconv"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// expInaccurate returns the users whose stored total is not the sum of
// their held tiers' rewards.
func expInaccurate(t *testing.T, conn *gorm.DB) map[int64][2]int64 {
	t.Helper()

	var users []db.User

	conn.Find(&users)

	wrong := map[int64][2]int64{}

	for _, user := range users {
		var earned int64

		conn.Model(&db.Award{}).
			Joins("JOIN achievement_definitions ON achievement_definitions.id = awards.achievement_definition_id").
			Where("awards.user_id = ?", user.ID).
			Select("COALESCE(SUM(achievement_definitions.exp_reward), 0)").
			Scan(&earned)

		if user.ExpTotal != earned {
			wrong[user.ID] = [2]int64{user.ExpTotal, earned}
		}
	}

	return wrong
}

// TestProofExpEngine checks ENG-EXP-1, awarding through Engine.Process keeps
// totals accurate, and ENG-EXP-2, RecomputeEXP and RecomputeAll restore
// accuracy from any stored total.
func TestProofExpEngine(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(9, 10))

	for run := range 5 {
		conn := testConn(t)
		engine := New(conn)
		id := int64(0)

		for _, criteria := range []string{catalog.CriteriaCommits, catalog.CriteriaComments, catalog.CriteriaActiveDays, catalog.CriteriaActivityStreak} {
			for tier := range int64(3) {
				id++

				err := conn.Create(&db.AchievementDefinition{
					GitLabAchievementID: id, CriteriaKey: criteria, Name: criteria, Tier: tier + 1,
					Threshold: 1 + tier*(1+random.Int64N(4)), ExpReward: random.Int64N(1000),
				}).Error
				if err != nil {
					t.Fatal(err)
				}
			}
		}

		for i := range 60 {
			kind := activity.KindCommit
			if random.IntN(2) == 0 {
				kind = activity.KindComment
			}

			err := engine.Process(t.Context(), &activity.Event{
				OccurredAt: time.Date(2024, time.May, 1+random.IntN(8), 10, 0, 0, 0, time.UTC),
				Kind:       kind,
				DedupKey:   "exp:" + strconv.Itoa(i),
				ActorID:    1 + random.Int64N(3),
				ProjectID:  1,
			})
			if err != nil {
				t.Fatal(err)
			}

			if wrong := expInaccurate(t, conn); len(wrong) > 0 {
				t.Fatalf("run %d, event %d: stored and earned totals differ: %v", run, i, wrong)
			}
		}

		var users []db.User

		conn.Find(&users)

		for _, user := range users {
			conn.Model(&user).Update("exp_total", random.Int64N(5000)-2500)
		}

		_, err := RecomputeEXP(t.Context(), conn, users[0].ID)
		if err != nil {
			t.Fatal(err)
		}

		if _, wrong := expInaccurate(t, conn)[users[0].ID]; wrong {
			t.Fatalf("run %d: RecomputeEXP left user %d inaccurate", run, users[0].ID)
		}

		_, err = RecomputeAll(t.Context(), conn)
		if err != nil {
			t.Fatal(err)
		}

		if wrong := expInaccurate(t, conn); len(wrong) > 0 {
			t.Fatalf("run %d: RecomputeAll left %v", run, wrong)
		}
	}
}
