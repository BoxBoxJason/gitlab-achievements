package bootstrap

import (
	"testing"

	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

// TestReconcileAwards_IgnoresHoldingsOfAnotherAccount checks that awards
// listed under a username now held by another account are neither adopted
// nor revoked.
func TestReconcileAwards_IgnoresHoldingsOfAnotherAccount(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	stale := seedUser(t, conn, write, "alice", 100)
	claimant := seedUser(t, conn, write, "bob", 200)
	tierOne := seedTier(t, conn, "commits", 1, 9)
	tierTwo := seedTier(t, conn, "commits", 2, 10)

	theirs := write.grantAward(tierOne.GitLabAchievementID, claimant.GitLabUserID)

	claimantAward := seedAward(t, conn, claimant.ID, tierOne.ID, appdb.AwardStatusAccepted)
	if err := conn.Model(&claimantAward).Update("git_lab_user_achievement_id", theirs.ID).Error; err != nil {
		t.Fatalf("failed to seed the claimant's GitLab ID: %v", err)
	}

	// GitLab now answers "alice" with the claimant's account.
	write.gitlabUserIDs["alice"] = claimant.GitLabUserID

	pending := seedAward(t, conn, stale.ID, tierOne.ID, appdb.AwardStatusPending)

	report, err := ReconcileAwards(t.Context(), write, conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Adopted != 0 || report.Failed != 1 || write.awardCalls != 0 {
		t.Fatalf("expected the lookup to fail without adopting or awarding, got %+v awardCalls=%d", report, write.awardCalls)
	}

	reloaded := reloadAward(t, conn, pending.ID)
	if reloaded.Status != appdb.AwardStatusFailed || reloaded.GitLabUserAchievementID != 0 {
		t.Errorf("expected the award to be failed with no GitLab ID, got %q/%d", reloaded.Status, reloaded.GitLabUserAchievementID)
	}

	// Reaching the next tier must not revoke the claimant's award either.
	seedAward(t, conn, stale.ID, tierTwo.ID, appdb.AwardStatusPending)

	if _, err = ReconcileAwards(t.Context(), write, conn); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if write.revokeCalls != 0 || theirs.RevokedAt != nil {
		t.Errorf("expected the claimant's award to stay live, got revokeCalls=%d revoked=%v", write.revokeCalls, theirs.RevokedAt != nil)
	}
}

// TestReconcileAwards_DoesNotRevokeAnAwardTheUserDoesNotHold checks that a
// recorded ID missing from the user's listing is not revoked.
func TestReconcileAwards_DoesNotRevokeAnAwardTheUserDoesNotHold(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	user := seedUser(t, conn, write, "alice", 100)
	other := seedUser(t, conn, write, "bob", 200)
	tierOne := seedTier(t, conn, "commits", 1, 9)
	tierTwo := seedTier(t, conn, "commits", 2, 10)

	theirs := write.grantAward(tierOne.GitLabAchievementID, other.GitLabUserID)

	misadopted := seedAward(t, conn, user.ID, tierOne.ID, appdb.AwardStatusAccepted)
	if err := conn.Model(&misadopted).Update("git_lab_user_achievement_id", theirs.ID).Error; err != nil {
		t.Fatalf("failed to seed the misadopted GitLab ID: %v", err)
	}

	seedAward(t, conn, user.ID, tierTwo.ID, appdb.AwardStatusPending)

	report, err := ReconcileAwards(t.Context(), write, conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Superseded != 1 || report.Confirmed != 1 {
		t.Fatalf("expected the lower tier superseded and the higher one delivered, got %+v", report)
	}

	if write.revokeCalls != 0 || theirs.RevokedAt != nil {
		t.Errorf("expected the other account's award to stay live, got revokeCalls=%d", write.revokeCalls)
	}

	if got := reloadAward(t, conn, misadopted.ID).Status; got != appdb.AwardStatusSuperseded {
		t.Errorf("expected the lower tier to be superseded, got %q", got)
	}
}

func TestReconcileAwards_PushesNothingForExcludedUsers(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	bot := seedUser(t, conn, write, "project_4_bot_beef", 100)
	def := seedTier(t, conn, "commits", 1, 9)
	award := seedAward(t, conn, bot.ID, def.ID, appdb.AwardStatusPending)

	err := conn.Model(&appdb.User{}).Where("id = ?", bot.ID).Update("excluded_reason", "bot").Error
	if err != nil {
		t.Fatalf("failed to exclude user: %v", err)
	}

	report, err := ReconcileAwards(t.Context(), write, conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if write.awardCalls != 0 || report.Confirmed != 0 {
		t.Fatalf("expected nothing pushed for an excluded user, got %d calls and %+v", write.awardCalls, report)
	}

	if reloaded := reloadAward(t, conn, award.ID); reloaded.Status != appdb.AwardStatusPending {
		t.Errorf("expected the award to be left as it was, got %q", reloaded.Status)
	}
}
