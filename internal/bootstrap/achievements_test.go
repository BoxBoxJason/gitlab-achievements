package bootstrap

import (
	"errors"
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func TestReconcileAchievements_CreatesMissingEntries(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	entries := []catalog.Entry{
		{CriteriaKey: "commits", Tier: 1, Threshold: 10, Name: "Committer I", Description: "Made 10 commits."},
		{CriteriaKey: "commits", Tier: 2, Threshold: 100, Name: "Committer II", Description: "Made 100 commits."},
	}

	report, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", entries)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Created != 2 || report.Updated != 0 || report.Unchanged != 0 {
		t.Fatalf("expected 2 created, got %+v", report)
	}

	var count int64
	conn.Model(&appdb.AchievementDefinition{}).Count(&count)

	if count != 2 {
		t.Errorf("expected 2 persisted achievement definitions, got %d", count)
	}
}

func TestReconcileAchievements_IdempotentOnRepeatRun(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	entries := []catalog.Entry{
		{CriteriaKey: "commits", Tier: 1, Threshold: 10, Name: "Committer I", Description: "Made 10 commits."},
	}

	if _, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", entries); err != nil {
		t.Fatalf("expected no error on first run, got: %v", err)
	}

	report, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", entries)
	if err != nil {
		t.Fatalf("expected no error on second run, got: %v", err)
	}

	if report.Created != 0 || report.Unchanged != 1 {
		t.Fatalf("expected 1 unchanged, 0 created on repeat run, got %+v", report)
	}

	var count int64
	conn.Model(&appdb.AchievementDefinition{}).Count(&count)

	if count != 1 {
		t.Errorf("expected no duplicate rows, got %d", count)
	}
}

func TestReconcileAchievements_UpdatesDriftedEntry(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	original := []catalog.Entry{
		{CriteriaKey: "commits", Tier: 1, Threshold: 10, Name: "Committer I", Description: "Made 10 commits."},
	}
	if _, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", original); err != nil {
		t.Fatalf("expected no error seeding, got: %v", err)
	}

	changed := []catalog.Entry{
		{CriteriaKey: "commits", Tier: 1, Threshold: 10, Name: "Committer I", Description: "Made 10 commits. Renamed."},
	}

	report, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", changed)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Updated != 1 {
		t.Fatalf("expected 1 updated, got %+v", report)
	}

	if write.updateCalls != 1 {
		t.Errorf("expected UpdateAchievement to be called once, got %d", write.updateCalls)
	}

	var def appdb.AchievementDefinition
	if err = conn.Where("criteria_key = ? AND tier = ?", "commits", 1).First(&def).Error; err != nil {
		t.Fatalf("failed to load persisted definition: %v", err)
	}

	if def.Description != "Made 10 commits. Renamed." {
		t.Errorf("expected persisted description to match catalog, got %q", def.Description)
	}
}

func TestReconcileAchievements_ThresholdOnlyChangeSkipsGitLabCall(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{}

	original := []catalog.Entry{
		{CriteriaKey: "commits", Tier: 1, Threshold: 10, Name: "Committer I", Description: "Made 10 commits."},
	}
	if _, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", original); err != nil {
		t.Fatalf("expected no error seeding, got: %v", err)
	}

	changed := []catalog.Entry{
		{CriteriaKey: "commits", Tier: 1, Threshold: 20, Name: "Committer I", Description: "Made 10 commits."},
	}

	report, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", changed)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Updated != 1 {
		t.Fatalf("expected 1 updated, got %+v", report)
	}

	if write.updateCalls != 0 {
		t.Errorf("expected no GitLab-side update for a local-only threshold change, got %d calls", write.updateCalls)
	}

	var def appdb.AchievementDefinition
	if err = conn.Where("criteria_key = ? AND tier = ?", "commits", 1).First(&def).Error; err != nil {
		t.Fatalf("failed to load persisted definition: %v", err)
	}

	if def.Threshold != 20 {
		t.Errorf("expected persisted threshold to be updated to 20, got %d", def.Threshold)
	}
}

func TestReconcileAchievements_CreateErrorIsNotPersisted(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeAchievementWriter{createErr: errors.New("permission denied")}

	entries := []catalog.Entry{
		{CriteriaKey: "commits", Tier: 1, Threshold: 10, Name: "Committer I", Description: "Made 10 commits."},
	}

	_, err := ReconcileAchievements(t.Context(), write, conn, 42, "achievements", entries)
	if err == nil {
		t.Fatal("expected an error, got nil")
	}

	var count int64
	conn.Model(&appdb.AchievementDefinition{}).Count(&count)

	if count != 0 {
		t.Errorf("expected no row to be persisted after a failed create, got %d", count)
	}
}
