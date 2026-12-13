// Package engine turns normalized activity into achievement awards.
//
// Cumulative criteria (commits, merge requests, pipelines) are running totals
// that every matching event advances. Set-derived criteria (active days,
// streaks, night-owl and early-bird days, projects contributed to) are
// updated from the sets the activity adds to. Every catalog tier whose
// threshold is reached is recorded as a db.AwardStatusPending award, and the
// user's EXP total is recomputed in the same transaction.
package engine

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/exclusion"
	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
)

// Engine evaluates activity against the achievement definitions stored in
// the database. It is safe for concurrent use.
type Engine struct {
	filter    Filter
	conn      *gorm.DB
	location  *time.Location
	processed atomic.Int64
	skipped   atomic.Int64
	awarded   atomic.Int64
}

// Filter decides whether the user behind an activity takes part. It is
// called outside the evaluation transaction.
type Filter interface {
	Check(ctx context.Context, gitlabUserID int64, username string) (exclusion.Reason, error)
}

// Option configures an Engine.
type Option func(*Engine)

// WithFilter skips activity from users the filter excludes.
func WithFilter(filter Filter) Option {
	return func(e *Engine) {
		e.filter = filter
	}
}

// WithLocation sets the time zone activity days and hours are read in. The
// default is UTC.
func WithLocation(location *time.Location) Option {
	return func(e *Engine) {
		e.location = location
	}
}

// New builds an Engine writing to conn.
func New(conn *gorm.DB, opts ...Option) *Engine {
	engine := &Engine{conn: conn, location: time.UTC}

	for _, opt := range opts {
		opt(engine)
	}

	return engine
}

// Stats summarizes what an Engine has done since it was built.
type Stats struct {
	// Processed counts events that advanced at least one counter.
	Processed int64
	// Skipped counts events that were duplicates, excluded or untracked.
	Skipped int64
	// Awarded counts achievement tiers newly earned.
	Awarded int64
}

// Stats returns a snapshot of the engine's counters.
func (e *Engine) Stats() Stats {
	return Stats{
		Processed: e.processed.Load(),
		Skipped:   e.skipped.Load(),
		Awarded:   e.awarded.Load(),
	}
}

// Process evaluates one activity event in a single transaction: it records
// the event as processed, advances the criteria it maps to and records an
// award for every tier reached. An already-processed event only adds its
// project to the user's project set.
//
// Untracked kinds, events without a valid actor and events from excluded
// users are skipped without being recorded as processed.
//
// Proof: ENG-DEDUP-1, ENG-COUNT-2 in _proofs/Proofs/Engine/Counting.lean.
func (e *Engine) Process(ctx context.Context, event *activity.Event) error {
	criteria := criteriaFor(event.Kind)
	if len(criteria) == 0 || event.ActorID <= 0 {
		e.skip("untracked")

		return nil
	}

	excluded, err := e.excluded(ctx, event)
	if err != nil {
		return err
	}

	if excluded {
		e.skip("excluded")

		return nil
	}

	// Producers date activity in different offsets.
	local := *event
	local.OccurredAt = event.OccurredAt.In(e.location)

	var result outcome

	err = e.conn.WithContext(ctx).Transaction(func(txn *gorm.DB) error {
		var txnErr error

		result, txnErr = processIn(txn, &local, criteria)

		return txnErr
	})
	if errors.Is(err, errActorExcluded) {
		e.skip("excluded")

		return nil
	}

	if err != nil {
		return fmt.Errorf("failed to evaluate %s activity %q: %w", event.Kind, event.DedupKey, err)
	}

	if result.counted {
		e.processed.Add(1)
		metrics.EngineEvent("counted")
	} else {
		e.skip("duplicate")
	}

	e.awarded.Add(int64(result.awarded))
	metrics.TiersAwarded(result.awarded)

	return nil
}

// Excludes reports whether the user's activity is left out of
// achievements.
func (e *Engine) Excludes(ctx context.Context, gitlabUserID int64, username string) (bool, error) {
	if e.filter == nil {
		return false, nil
	}

	reason, err := e.filter.Check(ctx, gitlabUserID, username)
	if err != nil {
		return false, fmt.Errorf("failed to check whether user %d is excluded: %w", gitlabUserID, err)
	}

	return reason != exclusion.Included, nil
}

// skip records an event that was not counted.
func (e *Engine) skip(reason string) {
	e.skipped.Add(1)
	metrics.EngineEvent(reason)
}

// excluded reports whether the event's actor is left out of achievements.
func (e *Engine) excluded(ctx context.Context, event *activity.Event) (bool, error) {
	return e.Excludes(ctx, event.ActorID, event.ActorUsername)
}

// outcome is the result of processing one event.
type outcome struct {
	// counted reports whether the event was new.
	counted bool
	// awarded is how many tiers the event awarded.
	awarded int
}

// processIn is Process's work inside its transaction.
func processIn(txn *gorm.DB, event *activity.Event, criteria []string) (outcome, error) {
	fresh, err := recordProcessed(txn, event)
	if err != nil {
		return outcome{}, err
	}

	if !fresh {
		awarded, repeatErr := evaluateRepeat(txn, event)

		return outcome{awarded: awarded}, repeatErr
	}

	awarded, err := evaluate(txn, event, criteria)

	return outcome{counted: true, awarded: awarded}, err
}
