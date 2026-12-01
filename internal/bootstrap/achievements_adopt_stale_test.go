package bootstrap

import (
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func TestReconcileAchievements_AdoptsWhenTheRecordedIDWentStale(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	entries := []catalog.Entry{
		{CriteriaKey: "commits", Tier: 1, Threshold: 10, Name: "Committer I", Description: "Made 10 commits."},
	}

	if _, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", entries); err != nil {
		t.Fatalf("expected no error seeding, got: %v", err)
	}

	var seeded appdb.AchievementDefinition
	if err := conn.Where("criteria_key = ? AND tier = ?", "commits", 1).First(&seeded).Error; err != nil {
		t.Fatalf("failed to load seeded definition: %v", err)
	}

	onGitLab := seeded.GitLabAchievementID

	// The row points at an achievement GitLab lacks, while GitLab holds one
	// under the same name.
	if err := conn.Model(&seeded).Update("git_lab_achievement_id", onGitLab+1000).Error; err != nil {
		t.Fatalf("failed to stale out the recorded achievement id: %v", err)
	}

	createsWhileSeeding := write.nextID

	report, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", entries)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Adopted != 1 || report.Recreated != 0 {
		t.Fatalf("expected the stale row to be adopted rather than recreated, got %+v", report)
	}

	if write.nextID != createsWhileSeeding {
		t.Errorf("expected no CreateAchievement call, %d more were made", write.nextID-createsWhileSeeding)
	}

	var rebound appdb.AchievementDefinition
	if err = conn.Where("criteria_key = ? AND tier = ?", "commits", 1).First(&rebound).Error; err != nil {
		t.Fatalf("failed to reload definition: %v", err)
	}

	if rebound.GitLabAchievementID != onGitLab {
		t.Errorf("expected the row to be pointed back at achievement %d, got %d", onGitLab, rebound.GitLabAchievementID)
	}

	if rebound.ID != seeded.ID {
		t.Errorf("expected the row to be rebound in place, got a different row id %d vs %d", rebound.ID, seeded.ID)
	}
}

func TestReconcileAchievements_CreatesWhenNoNameMatches(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	// An achievement under a name no catalog entry claims is somebody
	// else's, or an entry the catalog has since renamed. Either way it is
	// not adoptable, and the entry gets one of its own.
	write.nextID++
	other := "Something else entirely."
	write.achievements = map[int64]*gitlab.Achievement{
		write.nextID: {ID: write.nextID, Name: "Hand-made", Description: &other},
	}

	entries := []catalog.Entry{
		{CriteriaKey: "commits", Tier: 1, Threshold: 10, Name: "Committer I", Description: "Made 10 commits."},
	}

	report, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", entries)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Created != 1 || report.Adopted != 0 {
		t.Fatalf("expected 1 created and nothing adopted, got %+v", report)
	}

	if len(write.achievements) != 2 {
		t.Errorf("expected the unrelated achievement to be left alone alongside the new one, got %d", len(write.achievements))
	}
}
