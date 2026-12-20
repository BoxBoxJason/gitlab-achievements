//proof:target internal/engine

package engine

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// streakEpoch is day 0 of the day numbers the streak check uses.
var streakEpoch = time.Date(2020, time.January, 1, 12, 0, 0, 0, time.UTC)

// streakLongest returns the longest run of consecutive days in days.
func streakLongest(days map[int]bool) int64 {
	sorted := make([]int, 0, len(days))
	for day := range days {
		sorted = append(sorted, day)
	}

	slices.Sort(sorted)

	var longest, run int64

	for i, day := range sorted {
		if i > 0 && sorted[i-1] == day-1 {
			run++
		} else {
			run = 1
		}

		longest = max(longest, run)
	}

	return longest
}

// streakScenario adds the days in order through Engine.Process and checks
// the stored and recomputed streaks against the longest run after each one.
func streakScenario(t *testing.T, name string, order []int) {
	t.Helper()

	conn := testConn(t)
	engine := New(conn)
	days := map[int]bool{}

	for i, day := range order {
		days[day] = true

		err := engine.Process(t.Context(), &activity.Event{
			OccurredAt: streakEpoch.AddDate(0, 0, day),
			Kind:       activity.KindCommit,
			DedupKey:   "streak:" + strconv.Itoa(i),
			ActorID:    1,
			ProjectID:  1,
		})
		if err != nil {
			t.Fatalf("%s: day %d: %v", name, day, err)
		}

		want := streakLongest(days)

		var counter db.ProgressCounter

		err = conn.Where("criteria_key = ?", catalog.CriteriaActivityStreak).First(&counter).Error
		if err != nil {
			t.Fatalf("%s: day %d: %v", name, day, err)
		}

		if counter.Count != want {
			t.Fatalf("%s: after %d days ending with %d: stored streak %d, longest run %d", name, i+1, day, counter.Count, want)
		}

		totals, err := computeDayTotals(conn, counter.UserID)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if totals.streak != want {
			t.Fatalf("%s: after %d days: recomputed streak %d, longest run %d", name, i+1, totals.streak, want)
		}
	}
}

// streakRange returns the days from first to last inclusive.
func streakRange(first, last int) []int {
	days := make([]int, 0, last-first+1)
	for day := first; day <= last; day++ {
		days = append(days, day)
	}

	return days
}

// TestProofStreak checks ENG-STREAK-1 to ENG-STREAK-5 through Engine.Process,
// on runs shorter and longer than runWindow, joined in every direction.
func TestProofStreak(t *testing.T) {
	t.Parallel()

	// A run of 200, then a run of 100 completed by its middle day: the
	// sides are measured by bisection, since neither reaches the longest.
	bisected := slices.Concat(streakRange(0, 199), streakRange(300, 349), streakRange(351, 400), []int{350})
	// Two runs of 150 joined: each side spans the whole stored streak.
	joined := slices.Concat(streakRange(0, 149), streakRange(151, 300), []int{150})
	// Days added newest first, then a run extended at both ends.
	newestFirst := streakRange(0, 129)
	slices.Reverse(newestFirst)
	backwards := slices.Concat(newestFirst, streakRange(131, 200), []int{130, -1, 201})

	scenarios := map[string][]int{"bisected": bisected, "joined": joined, "backwards": backwards}

	random := rand.New(rand.NewPCG(1, 2))

	for seed := range 6 {
		var days []int

		start := 0
		for start < 500 {
			length := 1 + random.IntN(140)
			days = append(days, streakRange(start, start+length-1)...)
			start += length + 1 + random.IntN(2)
		}

		random.Shuffle(len(days), func(i, j int) { days[i], days[j] = days[j], days[i] })

		// Fill the gaps last, so long runs join.
		for day := range 500 {
			if !slices.Contains(days, day) && random.IntN(2) == 0 {
				days = append(days, day)
			}
		}

		scenarios["random"+strconv.Itoa(seed)] = days
	}

	for name, order := range scenarios {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			streakScenario(t, name, order)
		})
	}
}
