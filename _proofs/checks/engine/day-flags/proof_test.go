//proof:target internal/engine

package engine

import (
	"math/rand/v2"
	"strconv"
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// dayFlagsModel is the model's day rows: date to night-owl and early-bird flags.
type dayFlagsModel map[string][2]bool

// record is `record` of the model: a new day, or the flags latched on the existing one.
func (m dayFlagsModel) record(occurredAt time.Time) {
	hour := occurredAt.Hour()
	date := occurredAt.Format(time.DateOnly)
	flags := m[date]
	m[date] = [2]bool{flags[0] || hour < 5, flags[1] || (hour >= 5 && hour < 8)}
}

// totals is `recompute` of the model.
func (m dayFlagsModel) totals() [3]int64 {
	totals := [3]int64{int64(len(m)), 0, 0}

	for _, flags := range m {
		if flags[0] {
			totals[1]++
		}

		if flags[1] {
			totals[2]++
		}
	}

	return totals
}

// dayFlagsStored reads the active, night-owl and early-bird counters.
func dayFlagsStored(t *testing.T, engine *Engine) [3]int64 {
	t.Helper()

	var stored [3]int64

	for i, key := range []string{catalog.CriteriaActiveDays, catalog.CriteriaNightOwlDays, catalog.CriteriaEarlyBirdDays} {
		var counter db.ProgressCounter

		err := engine.conn.Where("criteria_key = ?", key).First(&counter).Error
		if err != nil {
			t.Fatal(err)
		}

		stored[i] = counter.Count
	}

	return stored
}

// TestProofDayFlags checks ENG-DAYS-1 to ENG-DAYS-4: random activity through
// Engine.Process, at every hour, on a few days, leaves counters equal to the
// model's recomputation, never decreasing, with one row per date.
func TestProofDayFlags(t *testing.T) {
	t.Parallel()

	for hour := range 24 {
		for _, minute := range []int{0, 59} {
			window := clockWindowOf(time.Date(2024, time.May, 3, hour, minute, 0, 0, time.UTC))
			if window.nightOwl && window.earlyBird {
				t.Fatalf("%02d:%02d is both night-owl and early-bird", hour, minute)
			}
		}
	}

	random := rand.New(rand.NewPCG(3, 4))
	base := time.Date(2024, time.May, 1, 0, 0, 0, 0, time.UTC)

	for run := range 8 {
		engine := New(testConn(t))
		model := dayFlagsModel{}

		var previous [3]int64

		for i := range 120 {
			occurredAt := base.Add(time.Duration(random.IntN(6*24*60)) * time.Minute)
			model.record(occurredAt)

			err := engine.Process(t.Context(), &activity.Event{
				OccurredAt: occurredAt,
				Kind:       activity.KindComment,
				DedupKey:   "flags:" + strconv.Itoa(i),
				ActorID:    1,
				ProjectID:  1,
			})
			if err != nil {
				t.Fatal(err)
			}

			stored := dayFlagsStored(t, engine)
			if stored != model.totals() {
				t.Fatalf("run %d, event %d at %s: stored %v, recomputed %v", run, i, occurredAt, stored, model.totals())
			}

			for k := range stored {
				if stored[k] < previous[k] {
					t.Fatalf("run %d, event %d: counters went from %v to %v", run, i, previous, stored)
				}
			}

			previous = stored

			var rows, dates int64

			engine.conn.Model(&db.ActivityDay{}).Count(&rows)
			engine.conn.Model(&db.ActivityDay{}).Distinct("date").Count(&dates)

			if rows != dates || rows != int64(len(model)) {
				t.Fatalf("run %d, event %d: %d rows for %d dates, model has %d", run, i, rows, dates, len(model))
			}
		}
	}
}
