//proof:target internal/api

package api

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// TestProofRanking checks RANK-1 and RANK-2: over random boards with tied
// totals and excluded users, paging through allTimeLeaderboard lists every
// participant once, and each listed rank is the user's rankOf. It checks
// RANK-3 on tierReached over random sorted definitions.
func TestProofRanking(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(41, 42))

	for run := range 40 {
		conn := testConn(t)
		ranks := &store{conn: conn}

		var participants []int64

		for _, id := range random.Perm(30) {
			user := db.User{GitLabUserID: int64(id + 1), Username: "u", ExpTotal: random.Int64N(5) * 100}
			if random.IntN(5) == 0 {
				user.ExcludedReason = "opted_out"
			} else {
				participants = append(participants, user.GitLabUserID)
			}

			err := conn.Create(&user).Error
			if err != nil {
				t.Fatal(err)
			}
		}

		size := 1 + random.IntN(7)

		var listed []int64

		for offset := 0; offset < 40; offset += size {
			entries, total, err := ranks.allTimeLeaderboard(t.Context(), page{limit: size, offset: offset})
			if err != nil {
				t.Fatal(err)
			}

			if total != int64(len(participants)) {
				t.Fatalf("run %d: total %d, want %d", run, total, len(participants))
			}

			for index, entry := range entries {
				var user db.User

				conn.Where("git_lab_user_id = ?", entry.GitLabUserID).First(&user)

				rank, err := rankOf(conn, &user)
				if err != nil {
					t.Fatal(err)
				}

				if entry.Rank != rank || entry.Rank != offset+index+1 {
					t.Fatalf("run %d: user %d listed at %d with rank %d, rankOf %d", run, user.GitLabUserID, offset+index+1, entry.Rank, rank)
				}

				listed = append(listed, entry.GitLabUserID)
			}
		}

		slices.Sort(participants)

		if !slices.Equal(slices.Sorted(slices.Values(listed)), participants) {
			t.Fatalf("run %d: pages listed %v, participants %v", run, listed, participants)
		}

		definitions := make([]db.AchievementDefinition, 1+random.IntN(8))
		for i := range definitions {
			definitions[i] = db.AchievementDefinition{Tier: 1 + random.Int64N(10), Threshold: random.Int64N(50)}
		}

		slices.SortStableFunc(definitions, func(a, b db.AchievementDefinition) int { return cmp.Compare(a.Threshold, b.Threshold) })

		for count := range int64(60) {
			var want int64

			for _, definition := range definitions {
				if definition.Threshold <= count {
					want = max(want, definition.Tier)
				}
			}

			if got := tierReached(definitions, count); got != want {
				t.Fatalf("run %d: at %d tierReached is %d, want %d over %v", run, count, got, want, definitions)
			}
		}
	}
}
