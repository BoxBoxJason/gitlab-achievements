package backfill

import (
	"reflect"
	"testing"
	"time"

	"gorm.io/gorm"

	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func testConn(t *testing.T) *gorm.DB {
	t.Helper()

	conn, err := appdb.Open("sqlite://:memory:")
	if err != nil {
		t.Fatalf("failed to open in-memory test database: %v", err)
	}

	if err = appdb.Migrate(conn); err != nil {
		t.Fatalf("failed to migrate test database: %v", err)
	}

	return conn
}

func TestProgress_RoundTrips(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	saved := progress{
		InFlight: map[int64]projectCursor{
			13: {EventsCursor: "2024-05-03", Phase: phasePipelines, LastPipelineID: 900},
			15: {Phase: phaseEvents},
		},
		LastProjectID: 12,
		ListedUpTo:    15,
	}

	if err := saveProgress(conn, &saved); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	loaded, err := loadProgress(conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if !reflect.DeepEqual(loaded, saved) {
		t.Errorf("expected %+v, got %+v", saved, loaded)
	}
}

func TestLoadProgress_UpgradesTheSingleProjectCursor(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	legacy := `{"events_cursor":"2024-05-03","phase":"pipelines","last_project_id":12,"current_project_id":13,"last_pipeline_id":900}`
	if err := conn.Create(&appdb.SyncState{Key: progressStateKey, Value: legacy}).Error; err != nil {
		t.Fatalf("failed to seed progress: %v", err)
	}

	loaded, err := loadProgress(conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	want := progress{
		InFlight:      map[int64]projectCursor{13: {EventsCursor: "2024-05-03", Phase: phasePipelines, LastPipelineID: 900}},
		LastProjectID: 12,
	}
	if !reflect.DeepEqual(loaded, want) {
		t.Errorf("expected %+v, got %+v", want, loaded)
	}
}

func TestProgress_OverwritesRatherThanAccumulating(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	for _, projectID := range []int64{1, 2, 3} {
		if err := saveProgress(conn, &progress{LastProjectID: projectID}); err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
	}

	var rows int64
	if err := conn.Model(&appdb.SyncState{}).Where("key = ?", progressStateKey).Count(&rows).Error; err != nil {
		t.Fatalf("failed to count sync state rows: %v", err)
	}

	if rows != 1 {
		t.Errorf("expected the cursor to stay a single row, got %d", rows)
	}

	loaded, err := loadProgress(conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if loaded.LastProjectID != 3 {
		t.Errorf("expected the latest cursor, got %+v", loaded)
	}
}

func TestLoadProgress_EmptyBeforeAnyRun(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	loaded, err := loadProgress(conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if !reflect.DeepEqual(loaded, progress{}) {
		t.Errorf("expected a zero cursor, got %+v", loaded)
	}
}

func TestLoadProgress_RejectsCorruptState(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	if err := conn.Create(&appdb.SyncState{Key: progressStateKey, Value: "not json"}).Error; err != nil {
		t.Fatalf("failed to seed corrupt state: %v", err)
	}

	_, err := loadProgress(conn)
	if err == nil {
		t.Fatal("expected an error for unreadable progress, got nil")
	}
}

func TestCompletedAt_ReportsTheWatermark(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	_, found, err := CompletedAt(conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if found {
		t.Fatal("expected no watermark before any backfill ran")
	}

	finishedAt := time.Date(2024, time.May, 3, 10, 0, 0, 0, time.UTC)

	if err = markCompleted(conn, finishedAt); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	completedAt, found, err := CompletedAt(conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if !found || !completedAt.Equal(finishedAt) {
		t.Errorf("expected %s, got %s (found=%t)", finishedAt, completedAt, found)
	}
}

func TestMarkCompleted_DropsTheInFlightCursor(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	if err := saveProgress(conn, &progress{LastProjectID: 12, InFlight: map[int64]projectCursor{13: {Phase: phaseEvents}}}); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if err := markCompleted(conn, time.Now()); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	loaded, err := loadProgress(conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if !reflect.DeepEqual(loaded, progress{}) {
		t.Errorf("expected the cursor to be cleared once history was fully walked, got %+v", loaded)
	}
}

func TestProjectCursor_EventsFloor(t *testing.T) {
	t.Parallel()

	since := time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		since time.Time
		want  time.Time
		name  string
		state projectCursor
	}{
		{
			name:  "no window and no cursor walks everything",
			state: projectCursor{},
			want:  time.Time{},
		},
		{
			name:  "window alone",
			state: projectCursor{},
			since: since,
			want:  since,
		},
		{
			name:  "cursor alone",
			state: projectCursor{EventsCursor: "2024-05-03"},
			want:  time.Date(2024, time.May, 3, 0, 0, 0, 0, time.UTC),
		},
		{
			name:  "a cursor past the window wins, so resuming never re-walks",
			state: projectCursor{EventsCursor: "2024-05-03"},
			since: since,
			want:  time.Date(2024, time.May, 3, 0, 0, 0, 0, time.UTC),
		},
		{
			name:  "a window past the cursor wins, so a narrowed window is honored",
			state: projectCursor{EventsCursor: "2023-01-01"},
			since: since,
			want:  since,
		},
		{
			name:  "an unreadable cursor falls back to the window",
			state: projectCursor{EventsCursor: "garbage"},
			since: since,
			want:  since,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := tc.state.eventsFloor(tc.since)
			if !got.Equal(tc.want) {
				t.Errorf("expected %s, got %s", tc.want, got)
			}
		})
	}
}

func TestRun_DropsTheCursorOfAnInFlightProjectNoLongerListed(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	reader := pushOnEach(3, 4)

	saved := progress{InFlight: map[int64]projectCursor{2: {Phase: phaseEvents}}, LastProjectID: 1, ListedUpTo: 3}
	run := newRunner(reader, conn, &recorder{}, &Options{}, &saved)

	if _, walk := run.list(reader.projects[0]); walk {
		t.Error("expected project 3, finished by the earlier run, not to be walked")
	}

	if _, walk := run.list(reader.projects[1]); !walk {
		t.Fatal("expected project 4 to be walked")
	}

	if err := run.finish(4, countWalked); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	got, err := loadProgress(conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if !reflect.DeepEqual(got, progress{LastProjectID: 4, ListedUpTo: 4}) {
		t.Errorf("expected the watermark past the unlisted project, got %+v", got)
	}
}
