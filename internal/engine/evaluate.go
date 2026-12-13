package engine

import (
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// evaluate applies a new event to the cumulative criteria its kind maps to,
// to the day-derived criteria and to the user's project set, then
// recomputes the user's EXP total if anything was awarded. It returns how
// many tiers were newly awarded.
func evaluate(txn *gorm.DB, event *activity.Event, criteria []string) (int, error) {
	user, err := upsertUser(txn, event)
	if err != nil {
		return 0, err
	}

	err = claimParticipant(txn, user)
	if err != nil {
		return 0, err
	}

	var awarded int

	for _, criteriaKey := range criteria {
		count, incErr := incrementCounter(txn, user.ID, criteriaKey, event.Weight())
		if incErr != nil {
			return 0, incErr
		}

		earned, awardErr := awardReachedTiers(txn, user.ID, criteriaKey, count, event.OccurredAt)
		if awardErr != nil {
			return 0, awardErr
		}

		awarded += earned
	}

	earned, err := evaluateSets(txn, user.ID, event)
	if err != nil {
		return 0, err
	}

	awarded += earned

	if awarded == 0 {
		return 0, nil
	}

	_, err = persistExp(txn, user.ID)
	if err != nil {
		return 0, err
	}

	return awarded, nil
}

// evaluateSets adds the event to the user's activity-day set (when its actor
// was present for it) and project set. It returns how many tiers were newly
// awarded.
func evaluateSets(txn *gorm.DB, userID int64, event *activity.Event) (int, error) {
	var awarded int

	if presentFor(event.Kind) {
		earned, err := evaluateDays(txn, userID, event.OccurredAt)
		if err != nil {
			return 0, err
		}

		awarded += earned
	}

	earned, err := evaluateProjects(txn, userID, event)
	if err != nil {
		return 0, err
	}

	return awarded + earned, nil
}

// evaluateDays records the day of the activity and, when the day set
// changed, updates the day-derived criteria. It returns how many tiers
// were newly awarded.
func evaluateDays(txn *gorm.DB, userID int64, occurredAt time.Time) (int, error) {
	change, err := recordActivityDay(txn, userID, occurredAt)
	if err != nil || !change.changed() {
		return 0, err
	}

	update, err := updatedDayTotals(txn, userID, occurredAt.Format(dayLayout), change)
	if err != nil {
		return 0, err
	}

	var awarded int

	for _, criteriaKey := range dayCriteria {
		value := update.totals.value(criteriaKey)

		err = storeDayCounter(txn, userID, criteriaKey, value, update.stored)
		if err != nil {
			return 0, err
		}

		earned, awardErr := awardReachedTiers(txn, userID, criteriaKey, value, occurredAt)
		if awardErr != nil {
			return 0, awardErr
		}

		awarded += earned
	}

	return awarded, nil
}
