package bootstrap

import (
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

// The sweep is what covers a database that no longer knows what was
// registered: the hooks are still on GitLab and are recognized by their URL.
func TestRemoveWebhooks_SweepRemovesHooksWithNoRecord(t *testing.T) {
	t.Parallel()

	conn, read, write := installed(t, config.HookScopeProject, nil)

	err := conn.Where("1 = 1").Delete(&appdb.RegisteredHook{}).Error
	if err != nil {
		t.Fatalf("failed to simulate a lost database: %v", err)
	}

	report, err := RemoveWebhooks(t.Context(), read, write, conn, hookCfg(config.HookScopeProject), testWebhookURL, CleanupOptions{Sweep: true})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Deleted != 3 {
		t.Errorf("expected the sweep to find all three hooks by url, got %+v", report)
	}

	if report.Swept != 3 {
		t.Errorf("expected all three projects to be enumerated, got %+v", report)
	}

	if totalHooks(write) != 0 {
		t.Errorf("expected gitlab to hold no hooks, got %d", totalHooks(write))
	}
}

// The sweep must not touch hooks belonging to anything else on the
// instance, which is the whole reason it matches on this app's URL.
func TestRemoveWebhooks_SweepLeavesForeignHooksAlone(t *testing.T) {
	t.Parallel()

	conn, read, write := installed(t, config.HookScopeProject, nil)

	foreign := &gitlab.ProjectHook{ID: 999, URL: "https://ci.example.com/hook", ProjectID: 10}
	write.projectHooks[10] = append(write.projectHooks[10], foreign)

	report, err := RemoveWebhooks(t.Context(), read, write, conn, hookCfg(config.HookScopeProject), testWebhookURL, CleanupOptions{Sweep: true})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Deleted != 3 {
		t.Errorf("expected only this app's hooks to be removed, got %+v", report)
	}

	if len(write.projectHooks[10]) != 1 || write.projectHooks[10][0].ID != 999 {
		t.Errorf("expected another integration's hook to survive, got %+v", write.projectHooks[10])
	}
}

// Under "auto" an instance that supports group hooks is swept for project
// hooks too: it may have been running the project scope before its license
// changed, and those hooks would otherwise be left behind forever.
func TestRemoveWebhooks_SweepCoversBothScopesUnderAuto(t *testing.T) {
	t.Parallel()

	conn, read, write := installed(t, config.HookScopeProject, &gitlab.License{Plan: "premium"})

	err := conn.Where("1 = 1").Delete(&appdb.RegisteredHook{}).Error
	if err != nil {
		t.Fatalf("failed to simulate a lost database: %v", err)
	}

	report, err := RemoveWebhooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL, CleanupOptions{Sweep: true})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(report.SweptScopes) != 2 {
		t.Errorf("expected auto to sweep both scopes on a paid instance, got %v", report.SweptScopes)
	}

	if report.Deleted != 3 || totalHooks(write) != 0 {
		t.Errorf("expected the project hooks a paid instance was left with to be removed, got %+v", report)
	}
}

// A free instance has never had a group hook registered on it, so sweeping
// for them is a pointless walk of every group on the instance.
func TestRemoveWebhooks_SweepSkipsGroupsWhereGroupHooksCannotExist(t *testing.T) {
	t.Parallel()

	conn, read, write := installed(t, config.HookScopeProject, nil)

	report, err := RemoveWebhooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL, CleanupOptions{Sweep: true})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(report.SweptScopes) != 1 || report.SweptScopes[0] != appdb.HookScopeProject {
		t.Errorf("expected only the project scope to be swept, got %v", report.SweptScopes)
	}

	if read.groupsOpt.TopLevelOnly != nil {
		t.Error("expected no group enumeration on an instance without group hooks")
	}
}
