package engine

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/exclusion"
)

// randomHistory builds events by a few users in a few projects, some of them
// duplicates, untracked or without an actor. A key always has the same actor.
func randomHistory(random *rand.Rand, count int) []activity.Event {
	kinds := []activity.Kind{activity.KindCommit, activity.KindPush, activity.KindMergeRequestLanded, activity.Kind("unknown")}
	events := make([]activity.Event, 0, count)

	for range count {
		key := random.Int64N(int64(count))
		actorID := key % 5
		events = append(events, activity.Event{
			OccurredAt:    time.Date(2024, time.May, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(random.IntN(20*24)) * time.Hour),
			Kind:          kinds[random.IntN(len(kinds))],
			DedupKey:      fmt.Sprintf("event:%d", key),
			ActorUsername: fmt.Sprintf("user%d", actorID),
			ActorID:       actorID,
			ProjectID:     random.Int64N(4),
			Count:         random.Int64N(4),
		})
	}

	return events
}

// storedState reads back everything evaluation stores, keyed on GitLab IDs.
func storedState(t *testing.T, conn *gorm.DB) map[string][]string {
	t.Helper()

	state := map[string][]string{}

	for name, query := range map[string]string{
		"counters": "SELECT u.git_lab_user_id || ':' || c.criteria_key || ':' || c.count FROM progress_counters c JOIN users u ON u.id = c.user_id ORDER BY 1",
		"awards":   "SELECT u.git_lab_user_id || ':' || a.achievement_definition_id || ':' || a.awarded_at FROM awards a JOIN users u ON u.id = a.user_id ORDER BY 1",
		"exp":      "SELECT git_lab_user_id || ':' || username || ':' || exp_total FROM users ORDER BY 1",
		"days":     "SELECT u.git_lab_user_id || ':' || d.date || ':' || d.night_owl || d.early_bird FROM activity_days d JOIN users u ON u.id = d.user_id ORDER BY 1",
		"events":   "SELECT event_id || ':' || event_type FROM processed_events ORDER BY 1",
	} {
		var rows []string
		if err := conn.Raw(query).Scan(&rows).Error; err != nil {
			t.Fatalf("failed to read %s: %v", name, err)
		}

		state[name] = rows
	}

	return state
}

func TestProcessBatch_StoresWhatProcessingOneByOneDoes(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(1, 2))

	for range 10 {
		events := randomHistory(random, 120)
		filter := WithFilter(stubFilter{reasons: map[int64]exclusion.Reason{3: exclusion.Bot}})

		single, batched := testConn(t), testConn(t)
		for _, conn := range []*gorm.DB{single, batched} {
			seedDefinitions(t, conn, catalog.CriteriaCommits, 1, 5, 10, 50)
			seedDefinitions(t, conn, catalog.CriteriaActivityStreak, 1, 3, 5)
		}

		one, many := New(single, filter), New(batched, filter)

		for i := range events {
			if err := one.Process(t.Context(), &events[i]); err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}
		}

		for start := 0; start < len(events); start += 50 {
			if err := many.ProcessBatch(t.Context(), events[start:min(start+50, len(events))]); err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}
		}

		if want, got := storedState(t, single), storedState(t, batched); !reflect.DeepEqual(got, want) {
			t.Fatalf("expected the batches to store %v, got %v", want, got)
		}

		if one.Stats() != many.Stats() {
			t.Errorf("expected stats %+v, got %+v", one.Stats(), many.Stats())
		}
	}
}

func TestProcessBatch_RecordsNothingWhenAnActivityFails(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	if err := conn.Create(&appdb.User{GitLabUserID: 200, Username: "bob", ExcludedReason: string(exclusion.OptedOut)}).Error; err != nil {
		t.Fatalf("failed to seed an excluded user: %v", err)
	}

	eng := New(conn)
	excluded := commitEvent("push:2", 1)
	excluded.ActorID, excluded.ActorUsername = 200, "bob"

	err := eng.ProcessBatch(t.Context(), []activity.Event{*commitEvent("push:1", 3), *excluded})
	if err == nil {
		t.Fatal("expected a user excluded behind the filter's back to fail the batch, got nil")
	}

	for name, rows := range storedState(t, conn) {
		if name != "exp" && len(rows) != 0 {
			t.Errorf("expected no %s, got %v", name, rows)
		}
	}

	if stats := eng.Stats(); stats != (Stats{}) {
		t.Errorf("expected nothing tallied, got %+v", stats)
	}
}

func TestProcessBatch_AcceptsABatchWithNothingToCount(t *testing.T) {
	t.Parallel()

	eng := New(testConn(t))

	if err := eng.ProcessBatch(t.Context(), []activity.Event{{Kind: "unknown", ActorID: 1}}); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if stats := eng.Stats(); stats.Skipped != 1 {
		t.Errorf("expected one skipped activity, got %+v", stats)
	}
}
