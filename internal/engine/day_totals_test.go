package engine

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

// storedDayTotals reads the day counters the engine stored for the only
// user.
func storedDayTotals(t *testing.T, eng *Engine) dayTotals {
	t.Helper()

	var totals dayTotals

	for _, criteriaKey := range dayCriteria {
		totals.set(criteriaKey, counterOrZero(t, eng.conn, criteriaKey))
	}

	return totals
}

// recomputedDayTotals reduces the only user's whole day set.
func recomputedDayTotals(t *testing.T, eng *Engine) dayTotals {
	t.Helper()

	var user appdb.User
	if err := eng.conn.First(&user).Error; err != nil {
		t.Fatalf("failed to load user: %v", err)
	}

	totals, err := computeDayTotals(eng.conn, user.ID)
	if err != nil {
		t.Fatalf("failed to recompute day totals: %v", err)
	}

	return totals
}

func TestProcess_IncrementalDayTotalsMatchARecomputation(t *testing.T) {
	t.Parallel()

	eng := New(testConn(t))
	random := rand.New(rand.NewPCG(1, 2))
	start := at(2024, time.January, 1, 0)

	// Days in random order over a span long enough for runs to cross
	// several streak query windows, at random hours so night-owl and
	// early-bird flags get set on existing days too.
	for step := range 600 {
		moment := start.AddDate(0, 0, random.IntN(3*runWindow)).Add(time.Duration(random.IntN(24)) * time.Hour)
		if step%7 == 0 {
			moment = start.AddDate(0, 0, step/7%(3*runWindow)).Add(2 * time.Hour)
		}

		processAll(t, eng, moment)

		if got, want := storedDayTotals(t, eng), recomputedDayTotals(t, eng); got != want {
			t.Fatalf("after %d events at %s: stored %+v, recomputed %+v", step+1, moment, got, want)
		}
	}
}

func TestProcess_StreakJoinsTwoRunsAcrossSeveralWindows(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	eng := New(conn)
	start := at(2024, time.January, 1, 10)
	gap := runWindow + 5

	for day := range 2*runWindow + 11 {
		if day != gap {
			processAll(t, eng, start.AddDate(0, 0, day))
		}
	}

	if got := counterOrZero(t, conn, catalog.CriteriaActivityStreak); got != int64(runWindow+5) {
		t.Fatalf("expected a run of %d days on each side of the gap, got %d", runWindow+5, got)
	}

	processAll(t, eng, start.AddDate(0, 0, gap))

	if got := counterOrZero(t, conn, catalog.CriteriaActivityStreak); got != int64(2*runWindow+11) {
		t.Errorf("expected the filled gap to join both runs into %d days, got %d", 2*runWindow+11, got)
	}
}

func TestProcess_RecomputesDayTotalsWhenACounterIsMissing(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	eng := New(conn)

	processAll(t, eng, at(2024, time.May, 1, 10), at(2024, time.May, 2, 10))

	err := conn.Where("criteria_key = ?", catalog.CriteriaActivityStreak).Delete(&appdb.ProgressCounter{}).Error
	if err != nil {
		t.Fatalf("failed to drop the streak counter: %v", err)
	}

	processAll(t, eng, at(2024, time.May, 3, 10))

	if got := counterOrZero(t, conn, catalog.CriteriaActivityStreak); got != 3 {
		t.Errorf("expected the streak recomputed from the day set, got %d", got)
	}
}

func TestProcess_MeasuresALongRunShorterThanTheLongestStreak(t *testing.T) {
	t.Parallel()

	eng := New(testConn(t))
	start := at(2024, time.January, 1, 10)
	longest := runWindow + 40
	shorter := runWindow + 6

	// A streak of longest days, a one-day gap, then a run of shorter days
	// that new days extend until it overtakes the first streak.
	for day := range longest {
		processAll(t, eng, start.AddDate(0, 0, day))
	}

	for day := longest + 1; day <= longest+shorter+(longest-shorter)+1; day++ {
		processAll(t, eng, start.AddDate(0, 0, day))

		if got, want := storedDayTotals(t, eng), recomputedDayTotals(t, eng); got != want {
			t.Fatalf("after day %d: stored %+v, recomputed %+v", day, got, want)
		}
	}

	if got := counterOrZero(t, eng.conn, catalog.CriteriaActivityStreak); got != int64(longest+1) {
		t.Errorf("expected the second run to overtake the first at %d days, got %d", longest+1, got)
	}
}
