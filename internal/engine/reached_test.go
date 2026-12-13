package engine

import (
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func TestAwardReached_AwardsATierALoweredThresholdReaches(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedDefinitions(t, conn, catalog.CriteriaCommits, 10)

	err := New(conn).Process(t.Context(), commitEvent("project_event:1:commit", 7))
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	err = conn.Model(&appdb.AchievementDefinition{}).Where("1 = 1").Update("threshold", 5).Error
	if err != nil {
		t.Fatalf("failed to lower the threshold: %v", err)
	}

	for _, want := range []int{1, 0} {
		awarded, awardErr := AwardReached(t.Context(), conn)
		if awardErr != nil || awarded != want {
			t.Fatalf("expected %d awards, got %d (%v)", want, awarded, awardErr)
		}
	}
}
