//proof:target internal/bootstrap

package bootstrap

import (
	"math/rand/v2"
	"strconv"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/engine"
)

// expRepairInaccurate returns the users whose stored total is not the sum of
// their held tiers' rewards.
func expRepairInaccurate(t *testing.T, conn *gorm.DB) map[int64][2]int64 {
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

// TestProofExpRepair checks ENG-EXP-3 and ENG-EXP-4, repairExpTotals after
// rewards and thresholds were rewritten without recomputing, and ENG-EXP-5,
// forget keeps every holder's total accurate.
func TestProofExpRepair(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(11, 12))

	for run := range 5 {
		conn := testConn(t)
		evaluate := engine.New(conn)
		id := int64(0)

		for _, criteria := range []string{catalog.CriteriaCommits, catalog.CriteriaComments} {
			for tier := range int64(4) {
				id++

				err := conn.Create(&db.AchievementDefinition{
					GitLabAchievementID: id, CriteriaKey: criteria, Name: criteria, Tier: tier + 1,
					Threshold: 1 + tier*(2+random.Int64N(4)), ExpReward: random.Int64N(1000),
				}).Error
				if err != nil {
					t.Fatal(err)
				}
			}
		}

		for i := range 40 {
			kind := activity.KindCommit
			if random.IntN(2) == 0 {
				kind = activity.KindComment
			}

			err := evaluate.Process(t.Context(), &activity.Event{
				OccurredAt: time.Date(2024, time.May, 1, 10, 0, 0, 0, time.UTC),
				Kind:       kind,
				DedupKey:   "repair:" + strconv.Itoa(i),
				ActorID:    1 + random.Int64N(4),
				ProjectID:  1,
			})
			if err != nil {
				t.Fatal(err)
			}
		}

		// An interrupted pass: rewards and thresholds saved, nothing recomputed.
		for definition := range id {
			conn.Model(&db.AchievementDefinition{}).Where("id = ?", definition+1).Updates(map[string]any{
				"exp_reward": random.Int64N(1000),
				"threshold":  1 + random.Int64N(10),
			})
		}

		_, err := repairExpTotals(t.Context(), conn)
		if err != nil {
			t.Fatal(err)
		}

		if wrong := expRepairInaccurate(t, conn); len(wrong) > 0 {
			t.Fatalf("run %d: repairExpTotals left %v", run, wrong)
		}

		cleanup := &achievementCleanup{conn: conn}

		for _, gitlabID := range random.Perm(int(id))[:3] {
			err = cleanup.forget(int64(gitlabID) + 1)
			if err != nil {
				t.Fatal(err)
			}

			if wrong := expRepairInaccurate(t, conn); len(wrong) > 0 {
				t.Fatalf("run %d: forgetting %d left %v", run, gitlabID+1, wrong)
			}
		}
	}
}
