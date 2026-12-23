package engine

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
)

// candidate is an event ready to be evaluated: its actor takes part, its kind
// advances criteria and its time is in the engine's zone.
type candidate struct {
	event    *activity.Event
	criteria []string
}

// actor identifies who an event is attributed to.
type actor struct {
	username string
	id       int64
}

// ProcessBatch evaluates events in order, as Process does, in a single
// transaction. On error none of them is recorded.
func (e *Engine) ProcessBatch(ctx context.Context, events []activity.Event) error {
	candidates := make([]candidate, 0, len(events))
	exclusions := map[actor]bool{}

	var untracked, excluded int

	for i := range events {
		event := &events[i]

		criteria := criteriaFor(event.Kind)
		if len(criteria) == 0 || event.ActorID <= 0 {
			untracked++

			continue
		}

		who := actor{id: event.ActorID, username: event.ActorUsername}

		out, known := exclusions[who]
		if !known {
			var err error

			out, err = e.excluded(ctx, event)
			if err != nil {
				return err
			}

			exclusions[who] = out
		}

		if out {
			excluded++

			continue
		}

		candidates = append(candidates, candidate{event: e.localized(event), criteria: criteria})
	}

	outcomes, err := e.processAll(ctx, candidates)
	if err != nil {
		return err
	}

	e.skipMany("untracked", untracked)
	e.skipMany("excluded", excluded)

	for _, result := range outcomes {
		e.tally(result)
	}

	return nil
}

// processAll evaluates candidates in one transaction and returns their
// outcomes in the same order.
func (e *Engine) processAll(ctx context.Context, candidates []candidate) ([]outcome, error) {
	if len(candidates) == 0 {
		return nil, nil
	}

	outcomes := make([]outcome, 0, len(candidates))

	err := e.conn.WithContext(ctx).Transaction(func(txn *gorm.DB) error {
		lockErr := lockActors(txn, candidates)
		if lockErr != nil {
			return lockErr
		}

		for _, next := range candidates {
			result, evalErr := processIn(txn, next.event, next.criteria)
			if evalErr != nil {
				return fmt.Errorf("%s activity %q: %w", next.event.Kind, next.event.DedupKey, evalErr)
			}

			outcomes = append(outcomes, result)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to evaluate a batch of %d activities: %w", len(candidates), err)
	}

	return outcomes, nil
}

// lockActors locks the rows of the candidates' users until the transaction
// ends, creating the missing ones. It does so in ascending ID order, so
// concurrent batches sharing users wait for each other instead of
// deadlocking.
func lockActors(txn *gorm.DB, candidates []candidate) error {
	actors := map[int64]*activity.Event{}

	for _, next := range candidates {
		if _, known := actors[next.event.ActorID]; !known {
			actors[next.event.ActorID] = next.event
		}
	}

	for _, gitlabUserID := range slices.Sorted(maps.Keys(actors)) {
		err := lockUser(txn, actors[gitlabUserID])
		if err != nil {
			return fmt.Errorf("failed to lock user %d: %w", gitlabUserID, err)
		}
	}

	return nil
}

// lockUser locks the row of the event's actor, creating it if needed.
func lockUser(txn *gorm.DB, event *activity.Event) error {
	lock := func() *gorm.DB {
		return txn.Model(&db.User{}).
			Where(&db.User{GitLabUserID: event.ActorID}).
			UpdateColumn("excluded_reason", gorm.Expr("excluded_reason"))
	}

	locked := lock()
	if locked.Error != nil || locked.RowsAffected > 0 {
		return locked.Error
	}

	err := txn.
		Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "git_lab_user_id"}}, DoNothing: true}).
		Create(&db.User{GitLabUserID: event.ActorID, Username: event.ActorUsername, AvatarURL: event.ActorAvatarURL}).Error
	if err != nil {
		return fmt.Errorf("failed to create the user: %w", err)
	}

	// Locks the row when a concurrent transaction created it.
	return lock().Error
}

// skipMany records count events that were not counted.
func (e *Engine) skipMany(reason string, count int) {
	for range count {
		e.skip(reason)
	}
}

// tally adds the outcome of a committed event to the engine's counters.
func (e *Engine) tally(result outcome) {
	if result.counted {
		e.processed.Add(1)
		metrics.EngineEvent("counted")
	} else {
		e.skip("duplicate")
	}

	e.awarded.Add(int64(result.awarded))
	metrics.TiersAwarded(result.awarded)
}

// localized returns event with its time in the engine's zone, as producers
// date activity in different offsets.
func (e *Engine) localized(event *activity.Event) *activity.Event {
	local := *event
	local.OccurredAt = event.OccurredAt.In(e.location)

	return &local
}
