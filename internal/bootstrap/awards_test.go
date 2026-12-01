package bootstrap

import (
	"errors"
	"testing"

	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func TestReconcileAwards_ConfirmsPendingAward(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	user := seedUser(t, conn, write, "alice", 100)
	def := seedTier(t, conn, "commits", 1, 9)
	award := seedAward(t, conn, user.ID, def.ID, appdb.AwardStatusPending)

	report, err := ReconcileAwards(t.Context(), write, conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Confirmed != 1 || report.Failed != 0 {
		t.Fatalf("expected 1 confirmed, got %+v", report)
	}

	if write.awardCalls != 1 {
		t.Errorf("expected AwardAchievement to be called once, got %d", write.awardCalls)
	}

	reloaded := reloadAward(t, conn, award.ID)

	if reloaded.Status != appdb.AwardStatusAccepted {
		t.Errorf("expected status %q, got %q", appdb.AwardStatusAccepted, reloaded.Status)
	}

	if reloaded.GitLabUserAchievementID == 0 {
		t.Error("expected the GitLab user-achievement ID to be recorded, got 0")
	}

	if reloaded.ShownOnProfile {
		t.Error("expected a fresh award to be unaccepted, since only its recipient can accept it")
	}
}

func TestReconcileAwards_MarksFailedOnRejection(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{awardErr: errors.New("422 unprocessable")}

	user := seedUser(t, conn, write, "bob", 101)
	def := seedTier(t, conn, "commits", 1, 9)
	award := seedAward(t, conn, user.ID, def.ID, appdb.AwardStatusPending)

	report, err := ReconcileAwards(t.Context(), write, conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Failed != 1 || report.Confirmed != 0 {
		t.Fatalf("expected 1 failed, got %+v", report)
	}

	if reloadAward(t, conn, award.ID).Status != appdb.AwardStatusFailed {
		t.Errorf("expected status %q", appdb.AwardStatusFailed)
	}
}

func TestReconcileAwards_RetriesPreviouslyFailedAward(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	user := seedUser(t, conn, write, "carol", 102)
	def := seedTier(t, conn, "commits", 1, 9)
	seedAward(t, conn, user.ID, def.ID, appdb.AwardStatusFailed)

	report, err := ReconcileAwards(t.Context(), write, conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Confirmed != 1 {
		t.Fatalf("expected the previously-failed award to be retried and confirmed, got %+v", report)
	}
}

func TestReconcileAwards_LeavesDeliveredAwardsAlone(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	user := seedUser(t, conn, write, "dave", 103)
	def := seedTier(t, conn, "commits", 1, 9)

	award := seedAward(t, conn, user.ID, def.ID, appdb.AwardStatusAccepted)
	if err := conn.Model(&award).Update("git_lab_user_achievement_id", 77).Error; err != nil {
		t.Fatalf("failed to seed the delivered award's GitLab ID: %v", err)
	}

	report, err := ReconcileAwards(t.Context(), write, conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report != (AwardsReport{}) || write.awardCalls != 0 {
		t.Errorf("expected a delivered award to be left untouched, got %+v awardCalls=%d", report, write.awardCalls)
	}
}

// TestReconcileAwards_AdoptsAwardGitLabAlreadyHolds checks that an award
// GitLab holds but that has no recorded ID is adopted, not awarded again.
func TestReconcileAwards_AdoptsAwardGitLabAlreadyHolds(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	user := seedUser(t, conn, write, "grace", 106)
	def := seedTier(t, conn, "commits", 1, 9)

	held := write.grantAward(def.GitLabAchievementID, user.GitLabUserID)
	held.ShowOnProfile = true

	award := seedAward(t, conn, user.ID, def.ID, appdb.AwardStatusAccepted)

	report, err := ReconcileAwards(t.Context(), write, conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Adopted != 1 || write.awardCalls != 0 {
		t.Fatalf("expected the existing award to be adopted rather than re-awarded, got %+v awardCalls=%d", report, write.awardCalls)
	}

	reloaded := reloadAward(t, conn, award.ID)

	if reloaded.GitLabUserAchievementID != held.ID {
		t.Errorf("expected the GitLab ID %d to be recovered, got %d", held.ID, reloaded.GitLabUserAchievementID)
	}

	if !reloaded.ShownOnProfile {
		t.Error("expected the recipient's acceptance to be read back from GitLab")
	}
}

// TestReconcileAwards_DoesNotReawardOnASecondPass checks that a second pass
// delivers nothing new.
func TestReconcileAwards_DoesNotReawardOnASecondPass(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	user := seedUser(t, conn, write, "heidi", 107)
	def := seedTier(t, conn, "commits", 1, 9)
	seedAward(t, conn, user.ID, def.ID, appdb.AwardStatusPending)

	for pass := range 3 {
		if _, err := ReconcileAwards(t.Context(), write, conn); err != nil {
			t.Fatalf("pass %d: expected no error, got: %v", pass, err)
		}
	}

	if write.awardCalls != 1 {
		t.Errorf("expected the award to be pushed exactly once across three passes, got %d", write.awardCalls)
	}
}
