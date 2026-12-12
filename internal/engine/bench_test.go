package engine

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

// benchHistoryDays is how many active days the benchmark user starts with.
const benchHistoryDays = 1000

// benchEpoch is the benchmark user's first active day.
var benchEpoch = time.Date(2022, time.January, 1, 10, 0, 0, 0, time.UTC)

// benchEngine returns an engine on a file-backed SQLite database holding
// the full catalog and a user active on benchHistoryDays consecutive days.
func benchEngine(b *testing.B) *Engine {
	b.Helper()

	conn, err := appdb.Open("sqlite://" + filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatal(err)
	}

	if err = appdb.Migrate(conn); err != nil {
		b.Fatal(err)
	}

	seedCatalog(b, conn)

	engine := New(conn)

	for day := range benchHistoryDays {
		event := benchEvent(fmt.Sprintf("seed:%d", day), benchEpoch.AddDate(0, 0, day))
		if err = engine.Process(b.Context(), event); err != nil {
			b.Fatal(err)
		}
	}

	return engine
}

// seedCatalog inserts every catalog tier as an achievement definition.
func seedCatalog(b *testing.B, conn *gorm.DB) {
	b.Helper()

	for i, entry := range catalog.V1() {
		definition := appdb.AchievementDefinition{
			GitLabAchievementID: int64(i + 1),
			CriteriaKey:         entry.CriteriaKey,
			Name:                entry.Name,
			Tier:                entry.Tier,
			Threshold:           entry.Threshold,
			ExpReward:           entry.Exp,
		}

		if err := conn.Create(&definition).Error; err != nil {
			b.Fatal(err)
		}
	}
}

// benchEvent is a three-commit push by the benchmark user.
func benchEvent(dedupKey string, occurredAt time.Time) *activity.Event {
	return &activity.Event{
		OccurredAt:    occurredAt,
		Kind:          activity.KindCommit,
		DedupKey:      dedupKey,
		ActorUsername: "alice",
		ActorID:       100,
		ProjectID:     7,
		Count:         3,
	}
}

// BenchmarkProcess_NewDay processes events that each add an active day to
// a long history.
func BenchmarkProcess_NewDay(b *testing.B) {
	engine := benchEngine(b)
	day := benchHistoryDays

	for b.Loop() {
		event := benchEvent(fmt.Sprintf("new-day:%d", day), benchEpoch.AddDate(0, 0, day))
		if err := engine.Process(b.Context(), event); err != nil {
			b.Fatal(err)
		}

		day++
	}
}

// BenchmarkProcess_SameDay processes new events on a day already active.
func BenchmarkProcess_SameDay(b *testing.B) {
	engine := benchEngine(b)
	occurredAt := benchEpoch.AddDate(0, 0, benchHistoryDays-1)
	seq := 0

	for b.Loop() {
		if err := engine.Process(b.Context(), benchEvent(fmt.Sprintf("same-day:%d", seq), occurredAt)); err != nil {
			b.Fatal(err)
		}

		seq++
	}
}

// BenchmarkProcess_Duplicate processes an event already counted.
func BenchmarkProcess_Duplicate(b *testing.B) {
	engine := benchEngine(b)
	event := benchEvent("seed:0", benchEpoch)

	for b.Loop() {
		if err := engine.Process(b.Context(), event); err != nil {
			b.Fatal(err)
		}
	}
}
