//proof:target internal/engine

package engine

import (
	"maps"
	"math/rand/v2"
	"strconv"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// countingKinds are the kinds the counting check sends, with their criteria.
var countingKinds = map[activity.Kind]string{
	activity.KindCommit:             catalog.CriteriaCommits,
	activity.KindPush:               catalog.CriteriaPushes,
	activity.KindMergeRequestMerged: catalog.CriteriaMergeRequestsMerged,
}

// countingState is what the model tracks: processed keys, counters by
// (user, criteria) and held (user, definition) pairs.
type countingState struct {
	processed map[string]bool
	counters  map[[2]string]int64
	held      map[[2]int64]int
}

// countingRead reads the state from the database.
func countingRead(t *testing.T, conn *gorm.DB) countingState {
	t.Helper()

	state := countingState{processed: map[string]bool{}, counters: map[[2]string]int64{}, held: map[[2]int64]int{}}

	var events []db.ProcessedEvent

	var counters []db.ProgressCounter

	var awards []db.Award

	if conn.Find(&events).Error != nil || conn.Find(&counters).Error != nil || conn.Find(&awards).Error != nil {
		t.Fatal("failed to read the state")
	}

	for _, event := range events {
		state.processed[event.EventID] = true
	}

	for _, counter := range counters {
		if _, cumulative := countingCriteria()[counter.CriteriaKey]; cumulative {
			state.counters[[2]string{strconv.FormatInt(counter.UserID, 10), counter.CriteriaKey}] = counter.Count
		}
	}

	for _, award := range awards {
		state.held[[2]int64{award.UserID, award.AchievementDefinitionID}]++
	}

	return state
}

// countingCriteria returns the set of criteria countingKinds feed.
func countingCriteria() map[string]bool {
	criteria := map[string]bool{}
	for _, key := range countingKinds {
		criteria[key] = true
	}

	return criteria
}

// countingReached returns the (user, definition) pairs whose threshold the counters reach.
func countingReached(t *testing.T, conn *gorm.DB, counters map[[2]string]int64) map[[2]int64]int {
	t.Helper()

	var definitions []db.AchievementDefinition

	conn.Find(&definitions)

	reached := map[[2]int64]int{}

	for key, count := range counters {
		user, _ := strconv.ParseInt(key[0], 10, 64)

		for _, definition := range definitions {
			if definition.CriteriaKey == key[1] && definition.Threshold <= count {
				reached[[2]int64{user, definition.ID}] = 1
			}
		}
	}

	return reached
}

// countingSeed stores a definition and returns it.
func countingSeed(t *testing.T, conn *gorm.DB, criteria string, tier, threshold int64) db.AchievementDefinition {
	t.Helper()

	var count int64

	conn.Model(&db.AchievementDefinition{}).Count(&count)

	definition := db.AchievementDefinition{
		GitLabAchievementID: count + 1, CriteriaKey: criteria, Name: criteria, Tier: tier, Threshold: threshold, ExpReward: tier,
	}

	err := conn.Create(&definition).Error
	if err != nil {
		t.Fatal(err)
	}

	return definition
}

// TestProofCounting checks ENG-DEDUP-1, ENG-DEDUP-2, ENG-COUNT-1, ENG-COUNT-2,
// ENG-AWARD-1 and ENG-AWARD-2 on random redelivered events through
// Engine.Process, and ENG-AWARD-3 through AwardReached after the thresholds
// change.
func TestProofCounting(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(7, 8))
	kinds := []activity.Kind{activity.KindCommit, activity.KindPush, activity.KindMergeRequestMerged}

	for run := range 6 {
		conn := testConn(t)
		engine := New(conn)

		for criteria := range countingCriteria() {
			threshold := int64(0)
			for tier := range int64(4) {
				threshold += 1 + random.Int64N(15)
				countingSeed(t, conn, criteria, tier+1, threshold)
			}
		}

		pool := make([]activity.Event, 30)
		for i := range pool {
			pool[i] = activity.Event{
				OccurredAt: time.Date(2024, time.May, 1+random.IntN(5), 10, 0, 0, 0, time.UTC),
				Kind:       kinds[random.IntN(len(kinds))],
				DedupKey:   "run" + strconv.Itoa(run) + ":" + strconv.Itoa(i),
				ActorID:    1 + random.Int64N(2),
				ProjectID:  1,
				Count:      random.Int64N(4),
			}
		}

		model := map[[2]string]int64{}
		seen := map[string]bool{}
		before := countingRead(t, conn)

		for range 150 {
			event := pool[random.IntN(len(pool))]

			err := engine.Process(t.Context(), &event)
			if err != nil {
				t.Fatal(err)
			}

			after := countingRead(t, conn)

			if seen[event.DedupKey] {
				if !maps.Equal(before.counters, after.counters) || !maps.Equal(before.held, after.held) {
					t.Fatalf("run %d: redelivering %q changed the state", run, event.DedupKey)
				}
			} else {
				seen[event.DedupKey] = true

				var user db.User

				conn.Where("git_lab_user_id = ?", event.ActorID).First(&user)
				model[[2]string{strconv.FormatInt(user.ID, 10), countingKinds[event.Kind]}] += event.Weight()
			}

			for key := range before.processed {
				if !after.processed[key] {
					t.Fatalf("run %d: %q is no longer processed", run, key)
				}
			}

			for key, count := range before.counters {
				if after.counters[key] < count {
					t.Fatalf("run %d: counter %v went from %d to %d", run, key, count, after.counters[key])
				}
			}

			if !maps.Equal(after.counters, model) {
				t.Fatalf("run %d: counters %v, distinct weights %v", run, after.counters, model)
			}

			if !maps.Equal(after.held, countingReached(t, conn, after.counters)) {
				t.Fatalf("run %d: held %v, reached %v", run, after.held, countingReached(t, conn, after.counters))
			}

			before = after
		}

		// Lower every threshold and add tiers: AwardReached catches up.
		conn.Session(&gorm.Session{AllowGlobalUpdate: true}).Model(&db.AchievementDefinition{}).
			Update("threshold", gorm.Expr("threshold / 2 + 1"))

		for criteria := range countingCriteria() {
			countingSeed(t, conn, criteria, 5, 1+random.Int64N(20))
		}

		_, err := AwardReached(t.Context(), conn)
		if err != nil {
			t.Fatal(err)
		}

		after := countingRead(t, conn)
		if !maps.Equal(after.held, countingReached(t, conn, after.counters)) {
			t.Fatalf("run %d: after AwardReached held %v, reached %v", run, after.held, countingReached(t, conn, after.counters))
		}
	}
}
