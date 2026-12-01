package bootstrap

import (
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func TestCreateAchievement_PersistsGitLabAchievementID(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	entry := catalog.Entry{CriteriaKey: "commits", Tier: 1, Threshold: 10, Name: "Committer I", Description: "desc"}
	if err := createAchievement(t.Context(), write, conn, 42, &entry); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var def appdb.AchievementDefinition
	if err := conn.Where("criteria_key = ? AND tier = ?", "commits", 1).First(&def).Error; err != nil {
		t.Fatalf("failed to load persisted definition: %v", err)
	}

	if def.GitLabAchievementID == 0 {
		t.Errorf("expected a non-zero GitLabAchievementID, got %d", def.GitLabAchievementID)
	}
}

func TestCreateAchievement_UploadsAvatarWhenConfigured(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	entry := catalog.Entry{CriteriaKey: "commits", Tier: 1, Threshold: 10, Name: "Committer I", Description: "desc", AvatarPath: "assets/commit.png"}
	if err := createAchievement(t.Context(), write, conn, 42, &entry); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if write.avatarUploads != 1 {
		t.Errorf("expected 1 avatar upload, got %d", write.avatarUploads)
	}

	var def appdb.AchievementDefinition
	if err := conn.Where("criteria_key = ? AND tier = ?", "commits", 1).First(&def).Error; err != nil {
		t.Fatalf("failed to load persisted definition: %v", err)
	}

	wantKey, err := entry.AvatarKey()
	if err != nil {
		t.Fatal(err)
	}

	if def.AvatarKey != wantKey {
		t.Errorf("expected persisted AvatarKey %q, got %q", wantKey, def.AvatarKey)
	}
}

func TestCreateAchievement_SkipsAvatarWhenNotConfigured(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	entry := catalog.Entry{CriteriaKey: "commits", Tier: 1, Threshold: 10, Name: "Committer I", Description: "desc"}
	if err := createAchievement(t.Context(), write, conn, 42, &entry); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if write.avatarUploads != 0 {
		t.Errorf("expected no avatar upload for an entry without AvatarPath, got %d", write.avatarUploads)
	}
}

func TestReconcileAchievements_UploadsAvatarOnceAddedToCatalog(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	withoutAvatar := []catalog.Entry{
		{CriteriaKey: "commits", Tier: 1, Threshold: 10, Name: "Committer I", Description: "Made 10 commits."},
	}
	if _, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", withoutAvatar); err != nil {
		t.Fatalf("expected no error seeding, got: %v", err)
	}

	withAvatar := []catalog.Entry{
		{CriteriaKey: "commits", Tier: 1, Threshold: 10, Name: "Committer I", Description: "Made 10 commits.", AvatarPath: "assets/commit.png"},
	}

	report, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", withAvatar)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Updated != 1 {
		t.Fatalf("expected 1 updated once an avatar is added to the catalog, got %+v", report)
	}

	if write.avatarUploads != 1 {
		t.Errorf("expected 1 avatar upload, got %d", write.avatarUploads)
	}

	var def appdb.AchievementDefinition
	if err = conn.Where("criteria_key = ? AND tier = ?", "commits", 1).First(&def).Error; err != nil {
		t.Fatalf("failed to load persisted definition: %v", err)
	}

	wantKey, err := withAvatar[0].AvatarKey()
	if err != nil {
		t.Fatal(err)
	}

	if def.AvatarKey != wantKey {
		t.Errorf("expected persisted AvatarKey %q, got %q", wantKey, def.AvatarKey)
	}
}

// Rows written before tiers had badges of their own record the bare asset
// path. Each must read as drifted and get its tier's badge, or every
// achievement already on GitLab would keep the unmarked art.
func TestReconcileAchievements_UploadsTierBadgeOverSharedArt(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	entries := []catalog.Entry{
		{CriteriaKey: "commits", Tier: 1, Threshold: 10, Name: "Committer I", Description: "Made 10 commits.", AvatarPath: "assets/commit.png"},
	}

	if _, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", entries); err != nil {
		t.Fatalf("expected no error seeding, got: %v", err)
	}

	err := conn.Model(&appdb.AchievementDefinition{}).Where("criteria_key = ?", "commits").
		Update("avatar_path", "assets/commit.png").Error
	if err != nil {
		t.Fatalf("failed to backdate the row: %v", err)
	}

	report, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", entries)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Updated != 1 {
		t.Fatalf("expected the shared-art achievement to be updated, got %+v", report)
	}

	if write.avatarUploads != 2 {
		t.Errorf("expected the badge to be uploaded over the shared art, got %d uploads total", write.avatarUploads)
	}

	report, err = ReconcileAchievements(t.Context(), write, conn, 42, "achievements", entries)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Unchanged != 1 || write.avatarUploads != 2 {
		t.Errorf("expected the badge to be uploaded once and then left alone, got %+v after %d uploads", report, write.avatarUploads)
	}
}
