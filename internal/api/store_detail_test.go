package api

import (
	"testing"

	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

// A user this app knows who has earned nothing is a different answer from
// a user it has never seen, and the two must not collapse into one.
func TestSummary_KnownUserWithNoEXPIsNotAMiss(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 0)

	s := &store{conn: conn}

	got, err := s.Summary(t.Context(), "alice")
	if err != nil {
		t.Fatalf("expected a known user with zero EXP to resolve, got: %v", err)
	}

	if got.ExpTotal != 0 {
		t.Errorf("expected 0 EXP, got %d", got.ExpTotal)
	}
}

func TestDetail_CarriesCountersAndAwards(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	userID := seedUser(t, conn, 42, "alice", 300)
	seedCounter(t, conn, userID, "commits", 412)
	seedAward(t, conn, userID, 3, 100, 300, appdb.AwardStatusAccepted)

	s := &store{conn: conn}

	got, err := s.Detail(t.Context(), "alice")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(got.Counters) != 1 || got.Counters[0].Count != 412 {
		t.Errorf("expected the commits counter, got %+v", got.Counters)
	}

	if len(got.Awards) != 1 {
		t.Fatalf("expected one award, got %d", len(got.Awards))
	}

	award := got.Awards[0]
	if award.CriteriaKey != "commits" || award.Tier != 3 || award.ExpReward != 300 || award.Threshold != 100 {
		t.Errorf("expected the award to carry its definition, got %+v", award)
	}
}

// EXP is paid the moment a tier is earned, whatever has happened to the
// award on GitLab's side since, so a superseded tier is still reported.
func TestDetail_ReportsAwardsOfEveryDeliveryStatus(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	userID := seedUser(t, conn, 42, "alice", 400)
	seedAward(t, conn, userID, 1, 10, 100, appdb.AwardStatusSuperseded)
	seedAward(t, conn, userID, 2, 50, 300, appdb.AwardStatusPending)

	s := &store{conn: conn}

	got, err := s.Detail(t.Context(), "alice")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(got.Awards) != 2 {
		t.Fatalf("expected both tiers regardless of status, got %d", len(got.Awards))
	}

	// Sorted by criteria then tier, so the superseded tier 1 comes first.
	if got.Awards[0].Status != appdb.AwardStatusSuperseded || got.Awards[1].Status != appdb.AwardStatusPending {
		t.Errorf("expected tiers ordered by tier number, got %+v", got.Awards)
	}
}

func TestDetail_EncodesEmptyCollectionsRatherThanNil(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 0)

	s := &store{conn: conn}

	got, err := s.Detail(t.Context(), "alice")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if got.Counters == nil || got.Awards == nil {
		t.Errorf("expected empty slices rather than nil, got counters=%v awards=%v", got.Counters, got.Awards)
	}
}

// An award whose definition has left the catalog describes an achievement
// that no longer exists; it is dropped rather than reported half-populated.
func TestDetail_SkipsAwardsWhoseDefinitionIsGone(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	userID := seedUser(t, conn, 42, "alice", 0)
	seedAward(t, conn, userID, 1, 10, 100, appdb.AwardStatusAccepted)

	if err := conn.Where("1 = 1").Delete(&appdb.AchievementDefinition{}).Error; err != nil {
		t.Fatalf("failed to delete definitions: %v", err)
	}

	s := &store{conn: conn}

	got, err := s.Detail(t.Context(), "alice")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(got.Awards) != 0 {
		t.Errorf("expected the orphaned award to be skipped, got %+v", got.Awards)
	}
}

func TestLeaderboard_OrdersByEXPDescending(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 1, "low", 10)
	seedUser(t, conn, 2, "high", 900)
	seedUser(t, conn, 3, "mid", 500)

	s := &store{conn: conn}

	board, err := s.Leaderboard(t.Context(), page{limit: 10}, window{period: PeriodAll})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	want := []string{"high", "mid", "low"}
	for i, username := range want {
		if board.Entries[i].Username != username {
			t.Errorf("expected rank %d to be %q, got %q", i+1, username, board.Entries[i].Username)
		}

		if board.Entries[i].Rank != i+1 {
			t.Errorf("expected rank %d, got %d", i+1, board.Entries[i].Rank)
		}
	}
}

// Repeated calls have to agree, which means ties cannot be left to
// whatever order the database happens to return.
func TestLeaderboard_BreaksTiesByUserID(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 30, "c", 100)
	seedUser(t, conn, 10, "a", 100)
	seedUser(t, conn, 20, "b", 100)

	s := &store{conn: conn}

	board, err := s.Leaderboard(t.Context(), page{limit: 10}, window{period: PeriodAll})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	want := []int64{10, 20, 30}
	for i, id := range want {
		if board.Entries[i].GitLabUserID != id {
			t.Errorf("expected rank %d to be user %d, got %d", i+1, id, board.Entries[i].GitLabUserID)
		}
	}
}

func TestLeaderboard_HonorsTheLimit(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	for i := range int64(5) {
		seedUser(t, conn, i+1, "user", (i+1)*10)
	}

	s := &store{conn: conn}

	board, err := s.Leaderboard(t.Context(), page{limit: 2}, window{period: PeriodAll})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(board.Entries) != 2 {
		t.Errorf("expected 2 entries, got %d", len(board.Entries))
	}
}
