package bootstrap

import (
	"testing"
	"time"

	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

// TestReconcileAwards_AwardsOnlyTheTopTier checks that only the highest
// tier per criteria is delivered.
func TestReconcileAwards_AwardsOnlyTheTopTier(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	user := seedUser(t, conn, write, "erin", 104)

	tierOne := seedTier(t, conn, "commits", 1, 11)
	tierTwo := seedTier(t, conn, "commits", 2, 12)
	tierThree := seedTier(t, conn, "commits", 3, 13)

	lower := seedAward(t, conn, user.ID, tierOne.ID, appdb.AwardStatusPending)
	middle := seedAward(t, conn, user.ID, tierTwo.ID, appdb.AwardStatusPending)
	top := seedAward(t, conn, user.ID, tierThree.ID, appdb.AwardStatusPending)

	report, err := ReconcileAwards(t.Context(), write, conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Confirmed != 1 || report.Superseded != 2 {
		t.Fatalf("expected 1 confirmed and 2 superseded, got %+v", report)
	}

	if write.awardCalls != 1 {
		t.Errorf("expected exactly one award call, got %d", write.awardCalls)
	}

	if write.revokeCalls != 0 {
		t.Errorf("expected no revoke calls for tiers GitLab never held, got %d", write.revokeCalls)
	}

	if got := reloadAward(t, conn, top.ID).Status; got != appdb.AwardStatusAccepted {
		t.Errorf("expected the top tier to be delivered, got %q", got)
	}

	for _, superseded := range []appdb.Award{lower, middle} {
		reloaded := reloadAward(t, conn, superseded.ID)

		if reloaded.Status != appdb.AwardStatusSuperseded {
			t.Errorf("expected the lower tier to be superseded, got %q", reloaded.Status)
		}

		if reloaded.GitLabUserAchievementID != 0 {
			t.Errorf("expected a superseded tier never pushed to GitLab to hold no ID, got %d", reloaded.GitLabUserAchievementID)
		}
	}
}

// TestReconcileAwards_RevokesTierASupersedingOneReplaces checks that a
// delivered tier is revoked once a higher one is delivered.
func TestReconcileAwards_RevokesTierASupersedingOneReplaces(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	user := seedUser(t, conn, write, "frank", 105)
	tierOne := seedTier(t, conn, "commits", 1, 11)
	tierTwo := seedTier(t, conn, "commits", 2, 12)

	held := write.grantAward(tierOne.GitLabAchievementID, user.GitLabUserID)

	delivered := seedAward(t, conn, user.ID, tierOne.ID, appdb.AwardStatusAccepted)
	if err := conn.Model(&delivered).Update("git_lab_user_achievement_id", held.ID).Error; err != nil {
		t.Fatalf("failed to seed the delivered award's GitLab ID: %v", err)
	}

	promoted := seedAward(t, conn, user.ID, tierTwo.ID, appdb.AwardStatusPending)

	report, err := ReconcileAwards(t.Context(), write, conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Confirmed != 1 || report.Superseded != 1 {
		t.Fatalf("expected the higher tier delivered and the lower one superseded, got %+v", report)
	}

	if write.revokeCalls != 1 {
		t.Errorf("expected the superseded tier to be revoked once, got %d", write.revokeCalls)
	}

	if held.RevokedAt == nil {
		t.Error("expected the superseded tier to be revoked on GitLab")
	}

	if got := reloadAward(t, conn, delivered.ID).Status; got != appdb.AwardStatusSuperseded {
		t.Errorf("expected the replaced tier to be superseded, got %q", got)
	}

	if got := reloadAward(t, conn, promoted.ID).Status; got != appdb.AwardStatusAccepted {
		t.Errorf("expected the new top tier to be delivered, got %q", got)
	}
}

// TestReconcileAwards_SupersessionIsPerCriteria makes sure the top-tier
// rule is scoped to one stack: reaching Committer III says nothing about
// which Reviewer tier should be on the profile.
func TestReconcileAwards_SupersessionIsPerCriteria(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	user := seedUser(t, conn, write, "ivan", 108)

	commits := seedTier(t, conn, "commits", 2, 21)
	reviews := seedTier(t, conn, "merge_requests_approved", 1, 31)

	seedAward(t, conn, user.ID, commits.ID, appdb.AwardStatusPending)
	seedAward(t, conn, user.ID, reviews.ID, appdb.AwardStatusPending)

	report, err := ReconcileAwards(t.Context(), write, conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Confirmed != 2 || report.Superseded != 0 {
		t.Fatalf("expected both criteria's top tiers delivered, got %+v", report)
	}
}

// TestReconcileAwards_RedeliversATierThatBecomesTopAgain checks that a
// superseded tier that becomes the highest again is delivered.
func TestReconcileAwards_RedeliversATierThatBecomesTopAgain(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	user := seedUser(t, conn, write, "ken", 110)
	tierOne := seedTier(t, conn, "commits", 1, 11)
	tierTwo := seedTier(t, conn, "commits", 2, 12)

	// A stack already reconciled: tier 2 delivered, tier 1 withdrawn.
	revoked := write.grantAward(tierOne.GitLabAchievementID, user.GitLabUserID)
	revokedAt := time.Now()
	revoked.RevokedAt = &revokedAt

	lower := seedAward(t, conn, user.ID, tierOne.ID, appdb.AwardStatusSuperseded)
	if err := conn.Model(&lower).Update("git_lab_user_achievement_id", revoked.ID).Error; err != nil {
		t.Fatalf("failed to seed the withdrawn award's GitLab ID: %v", err)
	}

	upper := seedAward(t, conn, user.ID, tierTwo.ID, appdb.AwardStatusAccepted)
	held := write.grantAward(tierTwo.GitLabAchievementID, user.GitLabUserID)

	if err := conn.Model(&upper).Update("git_lab_user_achievement_id", held.ID).Error; err != nil {
		t.Fatalf("failed to seed the delivered award's GitLab ID: %v", err)
	}

	// The retune drops tier 2, leaving tier 1 the top tier held.
	if err := conn.Delete(&upper).Error; err != nil {
		t.Fatalf("failed to drop the retuned-away award: %v", err)
	}

	report, err := ReconcileAwards(t.Context(), write, conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Confirmed != 1 {
		t.Fatalf("expected the surviving tier to be delivered again, got %+v", report)
	}

	reloaded := reloadAward(t, conn, lower.ID)

	if reloaded.Status != appdb.AwardStatusAccepted {
		t.Errorf("expected the surviving tier to be delivered, got %q", reloaded.Status)
	}

	if reloaded.GitLabUserAchievementID == revoked.ID {
		t.Error("expected a fresh GitLab award, since a revoked one cannot be un-revoked")
	}
}

// TestReconcileAwards_RevokesAnUnrecordedTierItSupersedes covers a pass that
// crashed between awarding a tier and recording its ID: once a higher tier
// supersedes it, GitLab's record is what says it is there to take back off.
func TestReconcileAwards_RevokesAnUnrecordedTierItSupersedes(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	user := seedUser(t, conn, write, "mallory", 111)
	tierOne := seedTier(t, conn, "commits", 1, 11)
	tierTwo := seedTier(t, conn, "commits", 2, 12)

	unrecorded := write.grantAward(tierOne.GitLabAchievementID, user.GitLabUserID)

	lower := seedAward(t, conn, user.ID, tierOne.ID, appdb.AwardStatusPending)
	seedAward(t, conn, user.ID, tierTwo.ID, appdb.AwardStatusPending)

	report, err := ReconcileAwards(t.Context(), write, conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Superseded != 1 || report.Confirmed != 1 {
		t.Fatalf("expected the lower tier superseded and the higher one delivered, got %+v", report)
	}

	if unrecorded.RevokedAt == nil || write.revokeCalls != 1 {
		t.Errorf("expected the unrecorded award to be revoked once, got revokeCalls=%d", write.revokeCalls)
	}

	if write.listAwardsCalls != 1 {
		t.Errorf("expected the holdings to be listed once for both tiers, got %d", write.listAwardsCalls)
	}

	if got := reloadAward(t, conn, lower.ID).Status; got != appdb.AwardStatusSuperseded {
		t.Errorf("expected the lower tier to be superseded, got %q", got)
	}
}

func TestReconcileAwards_LeavesSupersededAwardsSettled(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	user := seedUser(t, conn, write, "judy", 109)
	tierOne := seedTier(t, conn, "commits", 1, 11)
	tierTwo := seedTier(t, conn, "commits", 2, 12)

	seedAward(t, conn, user.ID, tierOne.ID, appdb.AwardStatusSuperseded)
	seedAward(t, conn, user.ID, tierTwo.ID, appdb.AwardStatusPending)

	report, err := ReconcileAwards(t.Context(), write, conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Superseded != 0 {
		t.Errorf("expected an already-superseded tier not to be counted again, got %+v", report)
	}
}
