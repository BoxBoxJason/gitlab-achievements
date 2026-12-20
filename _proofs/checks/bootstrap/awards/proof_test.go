//proof:target internal/bootstrap

package bootstrap

import (
	"errors"
	"math/rand/v2"
	"strconv"
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// TestProofAwards checks AWARD-1 on topTiers; AWARD-2 and AWARD-3, after a
// pass over random recorded awards and random prior GitLab state, GitLab
// holds each user's top tier per criteria once and nothing else of them;
// and AWARD-4, transitionAward leaves a row that changed since it was read.
func TestProofAwards(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(43, 44))
	statuses := []db.AwardStatus{db.AwardStatusPending, db.AwardStatusFailed, db.AwardStatusAccepted, db.AwardStatusSuperseded}

	for run := range 60 {
		conn := testConn(t)
		write := &fakeAchievementWriter{}

		var definitions []db.AchievementDefinition

		for _, criteria := range []string{"commits", "comments"} {
			for tier := range int64(4) {
				definitions = append(definitions, seedTier(t, conn, criteria, tier+1, int64(len(definitions)+1)))
			}
		}

		for user := range int64(3) {
			local := seedUser(t, conn, write, "user"+strconv.FormatInt(user, 10), 100+user)

			for _, definition := range definitions {
				if random.IntN(2) == 0 {
					continue
				}

				award := seedAward(t, conn, local.ID, definition.ID, db.AwardStatusPending)

				switch status := statuses[random.IntN(len(statuses))]; {
				case status == db.AwardStatusAccepted && random.IntN(2) == 0:
					// Delivered, its GitLab ID recorded.
					granted := write.grantAward(definition.GitLabAchievementID, local.GitLabUserID)
					conn.Model(&award).Updates(map[string]any{"status": status, "git_lab_user_achievement_id": granted.ID})
				case status == db.AwardStatusAccepted:
					// Delivered, the ID lost before it was recorded.
					write.grantAward(definition.GitLabAchievementID, local.GitLabUserID)
					conn.Model(&award).Update("status", status)
				default:
					conn.Model(&award).Update("status", status)
				}
			}
		}

		var awards []db.Award

		conn.Preload("AchievementDefinition").Find(&awards)

		byUser := map[int64][]db.Award{}
		for _, award := range awards {
			byUser[award.UserID] = append(byUser[award.UserID], award)
		}

		for pass := range 2 {
			_, err := ReconcileAwards(t.Context(), write, conn)
			if err != nil {
				t.Fatal(err)
			}

			for userID, held := range byUser {
				top := topTiers(held)

				want := map[int64]bool{}

				for _, award := range held {
					definition := award.AchievementDefinition
					if definition.Tier > top[definition.CriteriaKey] {
						t.Fatalf("run %d: topTiers %v is below held tier %d of %s", run, top, definition.Tier, definition.CriteriaKey)
					}

					if definition.Tier == top[definition.CriteriaKey] {
						want[definition.GitLabAchievementID] = true
					}
				}

				var user db.User

				conn.First(&user, userID)

				holds := map[int64]int{}

				for _, granted := range write.userAwards[user.GitLabUserID] {
					if granted.RevokedAt == nil {
						holds[granted.AchievementID]++
					}
				}

				for achievement, count := range holds {
					if !want[achievement] || count != 1 {
						t.Fatalf("run %d, pass %d: user %d holds achievement %d %d times, top tiers %v", run, pass, userID, achievement, count, want)
					}
				}

				for achievement := range want {
					if holds[achievement] != 1 {
						t.Fatalf("run %d, pass %d: user %d does not hold top tier %d", run, pass, userID, achievement)
					}
				}
			}
		}

		var stale db.Award

		conn.First(&stale, awards[random.IntN(len(awards))].ID)
		conn.Model(&db.Award{ID: stale.ID}).Updates(map[string]any{"status": db.AwardStatusFailed, "git_lab_user_achievement_id": 999_999})

		var before db.Award

		conn.First(&before, stale.ID)

		err := transitionAward(conn, &stale, map[string]any{"status": db.AwardStatusAccepted, "git_lab_user_achievement_id": 1})
		if !errors.Is(err, errAwardMoved) {
			t.Fatalf("run %d: a stale transition returned %v", run, err)
		}

		var after db.Award

		conn.First(&after, stale.ID)

		if after.Status != before.Status || after.GitLabUserAchievementID != before.GitLabUserAchievementID {
			t.Fatalf("run %d: a stale transition overwrote %+v with %+v", run, before, after)
		}
	}
}
