//proof:target internal/bootstrap

package bootstrap

import (
	"math/rand/v2"
	"path/filepath"
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// TestProofCascade checks DB-CASCADE-1 and DB-CASCADE-2: forget removes every
// award of the definition and keeps every other one, whether SQLite enforces
// foreign keys or not.
func TestProofCascade(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(13, 14))

	for _, pragma := range []string{"", "?_pragma=foreign_keys(1)"} {
		conn, err := db.Open("sqlite://" + filepath.Join(t.TempDir(), "cascade.db") + pragma)
		if err != nil {
			t.Fatal(err)
		}

		err = db.Migrate(conn)
		if err != nil {
			t.Fatal(err)
		}

		var enforced int

		conn.Raw("PRAGMA foreign_keys").Scan(&enforced)

		if (pragma != "") != (enforced == 1) {
			t.Fatalf("DSN %q: foreign_keys is %d", pragma, enforced)
		}

		for user := range int64(4) {
			conn.Create(&db.User{GitLabUserID: user + 1, Username: "u"})
		}

		for definition := range int64(6) {
			conn.Create(&db.AchievementDefinition{GitLabAchievementID: definition + 1, CriteriaKey: "commits", Name: "c", Tier: definition + 1, Threshold: 1})
		}

		var users, definitions []int64

		conn.Model(&db.User{}).Pluck("id", &users)
		conn.Model(&db.AchievementDefinition{}).Pluck("id", &definitions)

		for _, user := range users {
			for _, definition := range definitions {
				if random.IntN(2) == 0 {
					conn.Create(&db.Award{UserID: user, AchievementDefinitionID: definition, Status: db.AwardStatusAccepted, AwardedAt: time.Now().UTC()})
				}
			}
		}

		cleanup := &achievementCleanup{conn: conn}

		for _, gitlabID := range random.Perm(len(definitions)) {
			var before []db.Award

			conn.Find(&before)

			var definition db.AchievementDefinition

			conn.Where("git_lab_achievement_id = ?", gitlabID+1).First(&definition)

			err = cleanup.forget(int64(gitlabID) + 1)
			if err != nil {
				t.Fatal(err)
			}

			var after []db.Award

			conn.Find(&after)

			kept := map[int64]bool{}

			for _, award := range after {
				if award.AchievementDefinitionID == definition.ID {
					t.Fatalf("foreign_keys=%d: an award of forgotten definition %d remains", enforced, definition.ID)
				}

				kept[award.ID] = true
			}

			for _, award := range before {
				if award.AchievementDefinitionID != definition.ID && !kept[award.ID] {
					t.Fatalf("foreign_keys=%d: forgetting %d removed award %d of definition %d", enforced, definition.ID, award.ID, award.AchievementDefinitionID)
				}
			}
		}
	}
}
