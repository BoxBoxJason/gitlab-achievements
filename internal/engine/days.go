package engine

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

const (
	// dayLayout is the format of db.ActivityDay.Date.
	dayLayout = time.DateOnly
	// nightOwlUntilHour is the hour before which activity makes a
	// night-owl day.
	nightOwlUntilHour = 5
	// earlyBirdUntilHour is the hour before which activity from
	// nightOwlUntilHour onwards makes an early-bird day.
	earlyBirdUntilHour = 8
)

// dayCriteria are the criteria recomputed from a user's db.ActivityDay set.
//
//nolint:gochecknoglobals // a package-level lookup table, read-only after init
var dayCriteria = []string{
	catalog.CriteriaActiveDays,
	catalog.CriteriaActivityStreak,
	catalog.CriteriaNightOwlDays,
	catalog.CriteriaEarlyBirdDays,
}

// dayTotals is what one user's activity-day set adds up to.
type dayTotals struct {
	active    int64
	streak    int64
	nightOwl  int64
	earlyBird int64
}

// value returns the total for criteriaKey.
func (t *dayTotals) value(criteriaKey string) int64 {
	switch criteriaKey {
	case catalog.CriteriaActiveDays:
		return t.active
	case catalog.CriteriaActivityStreak:
		return t.streak
	case catalog.CriteriaNightOwlDays:
		return t.nightOwl
	case catalog.CriteriaEarlyBirdDays:
		return t.earlyBird
	default:
		return 0
	}
}

// clockWindow is the part of the day a moment falls in.
type clockWindow struct {
	nightOwl  bool
	earlyBird bool
}

// clockWindowOf returns the clock window occurredAt falls in.
//
// Proof: ENG-TZ-2 in _proofs/Proofs/Engine/Day.lean.
func clockWindowOf(occurredAt time.Time) clockWindow {
	hour := occurredAt.Hour()

	return clockWindow{
		nightOwl:  hour < nightOwlUntilHour,
		earlyBird: hour >= nightOwlUntilHour && hour < earlyBirdUntilHour,
	}
}

// recordActivityDay marks the day occurredAt falls on as active for the
// user, setting its night-owl and early-bird flags as needed. It reports
// what changed in the stored day set. A zero occurredAt is ignored.
//
// Proof: ENG-DAYS-1, ENG-DAYS-3 in _proofs/Proofs/Engine/DayFlags.lean.
func recordActivityDay(txn *gorm.DB, userID int64, occurredAt time.Time) (dayChange, error) {
	if occurredAt.IsZero() {
		return dayChange{}, nil
	}

	date := occurredAt.Format(dayLayout)
	window := clockWindowOf(occurredAt)

	var day db.ActivityDay

	err := txn.Where(&db.ActivityDay{UserID: userID, Date: date}).First(&day).Error

	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		day = db.ActivityDay{UserID: userID, Date: date, NightOwl: window.nightOwl, EarlyBird: window.earlyBird}

		err = txn.Create(&day).Error
		if err != nil {
			return dayChange{}, fmt.Errorf("failed to record activity on %s for user %d: %w", date, userID, err)
		}

		return dayChange{added: true, nightOwl: window.nightOwl, earlyBird: window.earlyBird}, nil
	case err != nil:
		return dayChange{}, fmt.Errorf("failed to load activity on %s for user %d: %w", date, userID, err)
	default:
		return latchClockWindow(txn, &day, window)
	}
}

// latchClockWindow sets whichever of the window's flags the day is missing,
// reporting which it set.
func latchClockWindow(txn *gorm.DB, day *db.ActivityDay, window clockWindow) (dayChange, error) {
	change := dayChange{
		nightOwl:  window.nightOwl && !day.NightOwl,
		earlyBird: window.earlyBird && !day.EarlyBird,
	}

	if !change.changed() {
		return change, nil
	}

	day.NightOwl = day.NightOwl || window.nightOwl
	day.EarlyBird = day.EarlyBird || window.earlyBird

	err := txn.Model(day).Updates(map[string]any{"night_owl": day.NightOwl, "early_bird": day.EarlyBird}).Error
	if err != nil {
		return dayChange{}, fmt.Errorf("failed to update activity on %s for user %d: %w", day.Date, day.UserID, err)
	}

	return change, nil
}

// computeDayTotals reduces a user's whole activity-day set to the values of
// the day-derived criteria. The streak is the longest run of consecutive days.
//
// Proof: ENG-STREAK-2 in _proofs/Proofs/Engine/Streak.lean.
func computeDayTotals(txn *gorm.DB, userID int64) (dayTotals, error) {
	var days []db.ActivityDay

	err := txn.Where(&db.ActivityDay{UserID: userID}).Order("date").Find(&days).Error
	if err != nil {
		return dayTotals{}, fmt.Errorf("failed to load activity days for user %d: %w", userID, err)
	}

	totals := dayTotals{active: int64(len(days))}

	var (
		run      int64
		previous time.Time
	)

	for i := range days {
		day := &days[i]

		if day.NightOwl {
			totals.nightOwl++
		}

		if day.EarlyBird {
			totals.earlyBird++
		}

		date, parseErr := time.Parse(dayLayout, day.Date)
		if parseErr != nil {
			continue
		}

		if !previous.IsZero() && date.Equal(previous.AddDate(0, 0, 1)) {
			run++
		} else {
			run = 1
		}

		previous = date

		if run > totals.streak {
			totals.streak = run
		}
	}

	return totals, nil
}
