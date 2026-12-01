package engine

import (
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func TestProcess_TracksNightOwlAndEarlyBirdDays(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	eng := New(conn)

	processAll(t, eng,
		at(2024, time.May, 1, 2),  // night owl
		at(2024, time.May, 2, 6),  // early bird
		at(2024, time.May, 3, 14), // neither
		at(2024, time.May, 4, 4),  // night owl
	)

	if got := counterOrZero(t, conn, catalog.CriteriaNightOwlDays); got != 2 {
		t.Errorf("expected 2 night owl days, got %d", got)
	}

	if got := counterOrZero(t, conn, catalog.CriteriaEarlyBirdDays); got != 1 {
		t.Errorf("expected 1 early bird day, got %d", got)
	}
}

func TestClockWindowOf_IsExclusiveAtTheBoundaries(t *testing.T) {
	t.Parallel()

	cases := []struct {
		hour      int
		nightOwl  bool
		earlyBird bool
	}{
		{hour: 0, nightOwl: true},
		{hour: 4, nightOwl: true},
		{hour: 5, earlyBird: true},
		{hour: 7, earlyBird: true},
		{hour: 8},
		{hour: 23},
	}

	for _, testCase := range cases {
		window := clockWindowOf(at(2024, time.May, 1, testCase.hour))

		if window.nightOwl != testCase.nightOwl || window.earlyBird != testCase.earlyBird {
			t.Errorf("at %02d:00 expected night owl %t and early bird %t, got %t and %t",
				testCase.hour, testCase.nightOwl, testCase.earlyBird, window.nightOwl, window.earlyBird)
		}
	}
}

func TestProcess_ADayCanBeBothNightOwlAndEarlyBird(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	eng := New(conn)

	// No single moment is both, but a day someone worked through the small
	// hours and was back before dawn is honestly both.
	processAll(t, eng,
		at(2024, time.May, 1, 2),
		at(2024, time.May, 1, 6),
	)

	if got := counterOrZero(t, conn, catalog.CriteriaNightOwlDays); got != 1 {
		t.Errorf("expected the day to count as a night owl day, got %d", got)
	}

	if got := counterOrZero(t, conn, catalog.CriteriaEarlyBirdDays); got != 1 {
		t.Errorf("expected the same day to count as an early bird day, got %d", got)
	}
}

func TestProcess_NightOwlDayCountsOnceHoweverBusy(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	eng := New(conn)

	processAll(t, eng,
		at(2024, time.May, 1, 1),
		at(2024, time.May, 1, 2),
		at(2024, time.May, 1, 3),
	)

	if got := counterOrZero(t, conn, catalog.CriteriaNightOwlDays); got != 1 {
		t.Errorf("expected one night owl day for one night, got %d", got)
	}
}

func TestProcess_LatchesTheFlagOnALaterEventInTheSameDay(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	eng := New(conn)

	// The afternoon comes first, so the day already exists by the time the
	// small-hours event for it arrives.
	processAll(t, eng,
		at(2024, time.May, 1, 15),
		at(2024, time.May, 1, 3),
	)

	if got := counterOrZero(t, conn, catalog.CriteriaNightOwlDays); got != 1 {
		t.Errorf("expected the existing day to be marked a night owl day, got %d", got)
	}
}

func TestRecordActivityDay_UsesTheReportedClock(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	eng := New(conn)

	// 01:30 at +02:00 is 23:30 the previous day in UTC; the reported local
	// day and hour apply.
	zone := time.FixedZone("test", 2*60*60)
	processAll(t, eng, time.Date(2024, time.May, 2, 1, 30, 0, 0, zone))

	var day appdb.ActivityDay
	if err := conn.First(&day).Error; err != nil {
		t.Fatalf("failed to load activity day: %v", err)
	}

	if day.Date != "2024-05-02" {
		t.Errorf("expected the reported date, got %q", day.Date)
	}

	if !day.NightOwl {
		t.Error("expected the reported hour to make it a night owl day")
	}
}
