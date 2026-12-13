package engine

import (
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// runWindow is how many days each streak query reads on one side of a day.
const runWindow = 64

// dayChange is what recording an activity changed in a user's day set.
type dayChange struct {
	// added reports a day that was not in the set.
	added bool
	// nightOwl and earlyBird report flags newly set on the day.
	nightOwl  bool
	earlyBird bool
}

// changed reports whether the day set changed.
func (c dayChange) changed() bool {
	return c.added || c.nightOwl || c.earlyBird
}

// dayUpdate is a user's day totals after a change to their day set.
type dayUpdate struct {
	// stored is the counters as they were stored before the change, nil
	// when they were recomputed from the whole set.
	stored *dayTotals
	totals dayTotals
}

// updatedDayTotals returns the user's day totals after change to the day
// set, derived from the stored day counters. When one of the counters is
// missing, the totals are recomputed from the whole set.
//
// Proof: ENG-STREAK-1 in _proofs/Proofs/Engine/Streak.lean.
func updatedDayTotals(txn *gorm.DB, userID int64, date string, change dayChange) (dayUpdate, error) {
	var counters []db.ProgressCounter

	err := txn.Where("user_id = ? AND criteria_key IN ?", userID, dayCriteria).Find(&counters).Error
	if err != nil {
		return dayUpdate{}, fmt.Errorf("failed to load day counters for user %d: %w", userID, err)
	}

	if len(counters) != len(dayCriteria) {
		totals, computeErr := computeDayTotals(txn, userID)

		return dayUpdate{totals: totals}, computeErr
	}

	stored := &dayTotals{}

	for i := range counters {
		stored.set(counters[i].CriteriaKey, counters[i].Count)
	}

	totals := stored.after(change)

	if change.added {
		run, runErr := runThrough(txn, userID, date, totals.streak)
		if runErr != nil {
			return dayUpdate{}, runErr
		}

		totals.streak = max(totals.streak, run)
	}

	return dayUpdate{totals: totals, stored: stored}, nil
}

// after returns the totals with change's new day and flags counted, the
// streak left as is.
func (t *dayTotals) after(change dayChange) dayTotals {
	updated := *t

	if change.added {
		updated.active++
	}

	if change.nightOwl {
		updated.nightOwl++
	}

	if change.earlyBird {
		updated.earlyBird++
	}

	return updated
}

// storeDayCounter writes value as the user's criteriaKey day counter. With
// the stored counters known, only a changed value is written.
func storeDayCounter(txn *gorm.DB, userID int64, criteriaKey string, value int64, stored *dayTotals) error {
	if stored == nil {
		return setCounter(txn, userID, criteriaKey, value)
	}

	if stored.value(criteriaKey) == value {
		return nil
	}

	err := txn.Model(&db.ProgressCounter{}).
		Where("user_id = ? AND criteria_key = ?", userID, criteriaKey).
		Update("count", value).Error
	if err != nil {
		return fmt.Errorf("failed to set %q counter for user %d: %w", criteriaKey, userID, err)
	}

	return nil
}

// set stores value as the total for criteriaKey.
func (t *dayTotals) set(criteriaKey string, value int64) {
	switch criteriaKey {
	case catalog.CriteriaActiveDays:
		t.active = value
	case catalog.CriteriaActivityStreak:
		t.streak = value
	case catalog.CriteriaNightOwlDays:
		t.nightOwl = value
	case catalog.CriteriaEarlyBirdDays:
		t.earlyBird = value
	default:
	}
}

// runThrough returns the length of the run of consecutive active days that
// contains date, just added to a set whose longest run was longest.
func runThrough(txn *gorm.DB, userID int64, date string, longest int64) (int64, error) {
	day, err := time.Parse(dayLayout, date)
	if err != nil {
		return 0, fmt.Errorf("unexpected activity date %q: %w", date, err)
	}

	before, err := consecutiveDays(txn, userID, day, -1, int(longest))
	if err != nil {
		return 0, err
	}

	after, err := consecutiveDays(txn, userID, day, 1, int(longest))
	if err != nil {
		return 0, err
	}

	return before + 1 + after, nil
}

// consecutiveDays counts the active days directly next to day, walking
// backwards for a negative step and forwards otherwise. The run was in the
// set before day was added, so it is at most longest days long. The
// nearest runWindow days are read in one query; a run reaching past them
// is measured by counting days in spans.
func consecutiveDays(txn *gorm.DB, userID int64, day time.Time, step, longest int) (int64, error) {
	dates, err := activeDatesWithin(txn, userID, day, step, runWindow)
	if err != nil {
		return 0, err
	}

	active := make(map[string]bool, len(dates))
	for _, date := range dates {
		active[date] = true
	}

	run := 0
	for run < runWindow && active[day.AddDate(0, 0, step*(run+1)).Format(dayLayout)] {
		run++
	}

	if run < runWindow || longest <= runWindow {
		return int64(run), nil
	}

	return longRun(txn, userID, day, step, longest)
}

// longRun measures a run of between runWindow and longest active days next
// to day: whole when all longest days are active, else by bisection.
//
// Proof: ENG-STREAK-3, ENG-STREAK-4 in _proofs/Proofs/Engine/Streak.lean.
func longRun(txn *gorm.DB, userID int64, day time.Time, step, longest int) (int64, error) {
	complete, err := spanComplete(txn, userID, day, step, longest)
	if err != nil || complete {
		return int64(longest), err
	}

	full, partial := runWindow, longest

	for partial-full > 1 {
		middle := full + (partial-full)>>1

		complete, err = spanComplete(txn, userID, day, step, middle)
		if err != nil {
			return 0, err
		}

		if complete {
			full = middle
		} else {
			partial = middle
		}
	}

	return int64(full), nil
}

// spanComplete reports whether all of the days next to day are active. Dates are unique per user, so counting them suffices.
func spanComplete(txn *gorm.DB, userID int64, day time.Time, step, days int) (bool, error) {
	span := spanBounds(day, step, days)

	var count int64

	err := txn.Model(&db.ActivityDay{}).
		Where("user_id = ? AND date BETWEEN ? AND ?", userID, span.first, span.last).
		Count(&count).Error
	if err != nil {
		return false, fmt.Errorf("failed to count activity days around %s for user %d: %w", day.Format(dayLayout), userID, err)
	}

	return count == int64(days), nil
}

// activeDatesWithin returns the active dates among the span days next to
// day.
func activeDatesWithin(txn *gorm.DB, userID int64, day time.Time, step, span int) ([]string, error) {
	bounds := spanBounds(day, step, span)

	var dates []string

	err := txn.Model(&db.ActivityDay{}).
		Where("user_id = ? AND date BETWEEN ? AND ?", userID, bounds.first, bounds.last).
		Pluck("date", &dates).Error
	if err != nil {
		return nil, fmt.Errorf("failed to load activity days around %s for user %d: %w", day.Format(dayLayout), userID, err)
	}

	return dates, nil
}

// dateRange is an inclusive range of dates in dayLayout.
type dateRange struct {
	first string
	last  string
}

// spanBounds returns the range covering the span days next to day.
func spanBounds(day time.Time, step, span int) dateRange {
	nearest := day.AddDate(0, 0, step).Format(dayLayout)
	farthest := day.AddDate(0, 0, step*span).Format(dayLayout)

	return dateRange{first: min(nearest, farthest), last: max(nearest, farthest)}
}
