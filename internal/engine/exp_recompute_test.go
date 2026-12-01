package engine

import (
	"testing"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func TestRecomputeAll_PicksUpARetunedCatalog(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	definitions := seedTiers(t, conn, catalog.CriteriaCommits, tier{threshold: 1, exp: 5})
	eng := New(conn)

	if err := eng.Process(t.Context(), commitEvent("project_event:1:commit", 1)); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	// Retune what the tier is worth.
	if err := conn.Model(&definitions[0]).Update("exp_reward", 50).Error; err != nil {
		t.Fatalf("failed to retune the definition: %v", err)
	}

	corrected, err := RecomputeAll(t.Context(), conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if corrected != 1 {
		t.Errorf("expected 1 user's total to be corrected, got %d", corrected)
	}

	if got := expFor(t, conn, 100); got != 50 {
		t.Errorf("expected the retuned reward to be reflected as 50 EXP, got %d", got)
	}
}

func TestRecomputeAll_LeavesCorrectTotalsAlone(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedTiers(t, conn, catalog.CriteriaCommits, tier{threshold: 1, exp: 5})
	eng := New(conn)

	if err := eng.Process(t.Context(), commitEvent("project_event:1:commit", 1)); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	corrected, err := RecomputeAll(t.Context(), conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if corrected != 0 {
		t.Errorf("expected an already-correct total to be left alone, got %d corrections", corrected)
	}
}

func TestRecomputeAll_ClearsATotalWithNoAwardsBehindIt(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	user := appdb.User{GitLabUserID: 100, Username: "alice", ExpTotal: 999}
	if err := conn.Create(&user).Error; err != nil {
		t.Fatalf("failed to seed user: %v", err)
	}

	corrected, err := RecomputeAll(t.Context(), conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if corrected != 1 {
		t.Errorf("expected the stale total to be corrected, got %d corrections", corrected)
	}

	if got := expFor(t, conn, 100); got != 0 {
		t.Errorf("expected a user with no awards to hold 0 EXP, got %d", got)
	}
}

func TestRecomputeAll_ScopesEachUsersTotalToTheirOwnAwards(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedTiers(t, conn, catalog.CriteriaCommits, tier{threshold: 1, exp: 5}, tier{threshold: 10, exp: 20})
	eng := New(conn)

	alice := commitEvent("project_event:1:commit", 10)

	bob := commitEvent("project_event:2:commit", 1)
	bob.ActorID = 200
	bob.ActorUsername = "bob"

	for _, event := range []*activity.Event{alice, bob} {
		if err := eng.Process(t.Context(), event); err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
	}

	// Wipe both totals so the sweep has to rebuild them from the awards.
	wipe := conn.Session(&gorm.Session{AllowGlobalUpdate: true})
	if err := wipe.Model(&appdb.User{}).Update("exp_total", 0).Error; err != nil {
		t.Fatalf("failed to clear totals: %v", err)
	}

	corrected, err := RecomputeAll(t.Context(), conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if corrected != 2 {
		t.Errorf("expected both users' totals to be rebuilt, got %d corrections", corrected)
	}

	if got := expFor(t, conn, 100); got != 25 {
		t.Errorf("expected alice to hold 25 EXP, got %d", got)
	}

	if got := expFor(t, conn, 200); got != 5 {
		t.Errorf("expected bob to hold 5 EXP, got %d", got)
	}
}
