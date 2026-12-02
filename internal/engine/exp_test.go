package engine

import (
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

// userFor loads the local row for a GitLab user ID.
func userFor(t *testing.T, conn *gorm.DB, gitlabUserID int64) appdb.User {
	t.Helper()

	var user appdb.User
	if err := conn.Where("git_lab_user_id = ?", gitlabUserID).First(&user).Error; err != nil {
		t.Fatalf("failed to load user %d: %v", gitlabUserID, err)
	}

	return user
}

// expFor returns a user's stored EXP total.
func expFor(t *testing.T, conn *gorm.DB, gitlabUserID int64) int64 {
	t.Helper()

	return userFor(t, conn, gitlabUserID).ExpTotal
}

func TestProcess_PaysEveryTierEarned(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedTiers(t, conn, catalog.CriteriaCommits, tier{threshold: 10, exp: 5}, tier{threshold: 100, exp: 20})
	eng := New(conn)

	// One event carrying a user's whole history crosses both tiers, so it
	// has to pay for both, not just the highest.
	if err := eng.Process(t.Context(), commitEvent("project_event:1:commit", 150)); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if got := expFor(t, conn, 100); got != 25 {
		t.Errorf("expected 25 EXP for both tiers, got %d", got)
	}
}

func TestProcess_PaysATierOnlyOnce(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedTiers(t, conn, catalog.CriteriaCommits, tier{threshold: 2, exp: 5})
	eng := New(conn)

	for i := range 5 {
		event := commitEvent("project_event:"+string(rune('a'+i))+":commit", 1)
		if err := eng.Process(t.Context(), event); err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
	}

	if got := expFor(t, conn, 100); got != 5 {
		t.Errorf("expected the tier to pay once however many events keep clearing it, got %d EXP", got)
	}
}

func TestProcess_PaysNothingForAnEventThatEarnsNothing(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedTiers(t, conn, catalog.CriteriaCommits, tier{threshold: 10, exp: 5})
	eng := New(conn)

	if err := eng.Process(t.Context(), commitEvent("project_event:1:commit", 9)); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	// The user exists with progress but no awards.
	if got := expFor(t, conn, 100); got != 0 {
		t.Errorf("expected no EXP below the threshold, got %d", got)
	}
}

func TestProcess_ReplayedActivityDoesNotPayTwice(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedTiers(t, conn, catalog.CriteriaCommits, tier{threshold: 1, exp: 5})
	eng := New(conn)

	event := commitEvent("project_event:1:commit", 1)

	for range 3 {
		if err := eng.Process(t.Context(), event); err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
	}

	if got := expFor(t, conn, 100); got != 5 {
		t.Errorf("expected a redelivered event to pay once, got %d EXP", got)
	}
}

func TestProcess_PaysForDayDerivedTiers(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedTiers(t, conn, catalog.CriteriaActiveDays, tier{threshold: 2, exp: 9})
	eng := New(conn)

	// The day-derived criteria are recomputed rather than incremented, so
	// their awards run down a different path and have to pay the same.
	processAll(t, eng,
		at(2024, time.May, 1, 10),
		at(2024, time.May, 2, 10),
	)

	if got := expFor(t, conn, 100); got != 9 {
		t.Errorf("expected the active-days tier to pay 9 EXP, got %d", got)
	}
}

func TestProcess_ExpIsPerUser(t *testing.T) {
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

	if got := expFor(t, conn, 100); got != 25 {
		t.Errorf("expected alice to hold 25 EXP, got %d", got)
	}

	if got := expFor(t, conn, 200); got != 5 {
		t.Errorf("expected bob to hold 5 EXP, got %d", got)
	}
}

func TestProcess_KeepsTheTotalAgreeingWithAFreshRecompute(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedDefinitions(t, conn, catalog.CriteriaCommits, 1, 5, 10, 50)
	seedDefinitions(t, conn, catalog.CriteriaActiveDays, 1, 2, 3)
	eng := New(conn)

	processAll(t, eng,
		at(2024, time.May, 1, 10),
		at(2024, time.May, 2, 10),
		at(2024, time.May, 3, 10),
	)

	accumulated := expFor(t, conn, 100)
	if accumulated == 0 {
		t.Fatal("expected the run to have earned something")
	}

	recomputed, err := RecomputeEXP(t.Context(), conn, userFor(t, conn, 100).ID)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if recomputed != accumulated {
		t.Errorf("expected a recompute to agree with the running total %d, got %d", accumulated, recomputed)
	}
}

func TestRecomputeEXP_CountsSupersededTiers(t *testing.T) {
	t.Parallel()

	// Hiding superseded tiers on the GitLab profile does not remove their EXP.
	conn := testConn(t)
	seedTiers(t, conn, catalog.CriteriaCommits, tier{threshold: 1, exp: 5}, tier{threshold: 10, exp: 20})
	eng := New(conn)

	if err := eng.Process(t.Context(), commitEvent("project_event:1:commit", 10)); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	total, err := RecomputeEXP(t.Context(), conn, userFor(t, conn, 100).ID)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if total != 25 {
		t.Errorf("expected the superseded tier to keep counting for 25 EXP in total, got %d", total)
	}
}

func TestRecomputeEXP_CountsAwardsWhateverTheirDeliveryStatus(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedTiers(t, conn, catalog.CriteriaCommits, tier{threshold: 1, exp: 5}, tier{threshold: 10, exp: 20})
	eng := New(conn)

	if err := eng.Process(t.Context(), commitEvent("project_event:1:commit", 10)); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	statuses := []appdb.AwardStatus{appdb.AwardStatusAccepted, appdb.AwardStatusFailed}

	var awards []appdb.Award
	if err := conn.Order("achievement_definition_id").Find(&awards).Error; err != nil {
		t.Fatalf("failed to load awards: %v", err)
	}

	for i, award := range awards {
		if err := conn.Model(&award).Update("status", statuses[i]).Error; err != nil {
			t.Fatalf("failed to set award status: %v", err)
		}
	}

	total, err := RecomputeEXP(t.Context(), conn, userFor(t, conn, 100).ID)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if total != 25 {
		t.Errorf("expected both awards to count for 25 EXP, got %d", total)
	}
}
