package bootstrap

import (
	"net/http"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func TestSyncHooks_IsIdempotentAcrossSweeps(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := twoGroupInstance()
	write := &fakeHookManager{license: &gitlab.License{Plan: "premium"}}

	_, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	firstAdds := write.addCalls

	report, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if write.addCalls != firstAdds {
		t.Errorf("expected the second sweep to register nothing new, got %d adds", write.addCalls-firstAdds)
	}

	if report.Created != 0 || report.Updated != 2 {
		t.Errorf("expected the second sweep to only re-apply configuration, got %+v", report)
	}

	// The stored ID is what keeps a sweep cheap: a direct lookup per target
	// rather than a scan of every hook on the group.
	if write.listCalls != 2 {
		t.Errorf("expected the second sweep to look hooks up by stored id, got %d list calls", write.listCalls)
	}

	// And exactly one request per target, not two. This sweep runs hourly
	// over every group (or every project) on the instance, so a redundant
	// read before each edit is a permanent doubling of its cost.
	if write.editCalls != 2 {
		t.Errorf("expected one request per target on a steady-state sweep, got %d edit calls for 2 targets", write.editCalls)
	}
}

func TestSyncHooks_RecreatesAHookDeletedOutOfBand(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := &fakeTargetLister{groups: []*gitlab.Group{{ID: 1}}}
	write := &fakeHookManager{license: &gitlab.License{Plan: "premium"}}

	_, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	// Someone deletes the hook in the GitLab UI.
	write.groupHooks[1] = nil

	report, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Created != 1 {
		t.Errorf("expected the deleted hook to be re-registered, got %+v", report)
	}
}

func TestSyncHooks_AdoptsAnExistingHookPointingAtThisApp(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := &fakeTargetLister{groups: []*gitlab.Group{{ID: 1}}}
	write := &fakeHookManager{
		license:    &gitlab.License{Plan: "premium"},
		groupHooks: map[int64][]*gitlab.GroupHook{1: {{ID: 77, URL: testWebhookURL}}},
	}

	report, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Created != 0 || report.Updated != 1 {
		t.Errorf("expected a hand-configured hook to be adopted rather than duplicated, got %+v", report)
	}

	storedID, err := loadHookID(conn, appdb.HookScopeGroup, 1)
	if err != nil || storedID != 77 {
		t.Errorf("expected the adopted hook id to be persisted, got id=%d err=%v", storedID, err)
	}
}

func TestSyncHooks_LeavesUnrelatedHooksAlone(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := &fakeTargetLister{groups: []*gitlab.Group{{ID: 1}}}
	write := &fakeHookManager{
		license:    &gitlab.License{Plan: "premium"},
		groupHooks: map[int64][]*gitlab.GroupHook{1: {{ID: 9, URL: "https://someone-elses-tool.example.com/hook"}}},
	}

	report, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Created != 1 {
		t.Errorf("expected a hook belonging to another tool to be left alone and a new one added, got %+v", report)
	}

	if write.editCalls != 0 {
		t.Errorf("expected no edits to an unrelated hook, got %d", write.editCalls)
	}
}

func TestSyncHooks_AppliesTheConfiguredSecret(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeHookManager{license: &gitlab.License{Plan: "premium"}}

	_, err := syncHooks(t.Context(), &fakeTargetLister{groups: []*gitlab.Group{{ID: 1}}}, write, conn,
		hookCfg(config.HookScopeAuto), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if write.lastToken != "s3cr3t" {
		t.Errorf("expected the hook to carry the configured secret, got %q", write.lastToken)
	}
}

// TestSyncHooks_ClearsWhatAHookManagerAddedToTheDelivery checks that a
// heal clears custom templates and headers.
func TestSyncHooks_ClearsWhatAHookManagerAddedToTheDelivery(t *testing.T) {
	t.Parallel()

	for _, scope := range []config.HookScope{config.HookScopeGroup, config.HookScopeProject} {
		conn := testConn(t)
		read := &fakeTargetLister{groups: []*gitlab.Group{{ID: 1}}, projects: []*gitlab.Project{groupProject(1)}}
		headers := func() []*gitlab.HookCustomHeader {
			return []*gitlab.HookCustomHeader{{Key: "X-Gitlab-Event"}, {Key: "X-Extra"}}
		}
		write := &fakeHookManager{
			groupHooks: map[int64][]*gitlab.GroupHook{1: {{
				ID: 77, URL: testWebhookURL, CustomWebhookTemplate: `{"user_id": 9001}`, CustomHeaders: headers(),
			}}},
			projectHooks: map[int64][]*gitlab.ProjectHook{1: {{
				ID: 78, URL: testWebhookURL, CustomWebhookTemplate: `{"user_id": 9001}`, CustomHeaders: headers(),
			}}},
		}

		_, err := syncHooks(t.Context(), read, write, conn, hookCfg(scope), testWebhookURL)
		if err != nil {
			t.Fatalf("%s: expected no error, got: %v", scope, err)
		}

		var template string

		var remaining int

		if scope == config.HookScopeGroup {
			template, remaining = write.groupHooks[1][0].CustomWebhookTemplate, len(write.groupHooks[1][0].CustomHeaders)
		} else {
			template, remaining = write.projectHooks[1][0].CustomWebhookTemplate, len(write.projectHooks[1][0].CustomHeaders)
		}

		if template != "" {
			t.Errorf("%s: expected the custom template cleared, got %q", scope, template)
		}

		if remaining != 0 {
			t.Errorf("%s: expected every custom header removed, %d left", scope, remaining)
		}
	}
}

func TestSyncHooks_SkipsTargetsItCannotManage(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := twoGroupInstance()
	write := &fakeHookManager{
		licenseErr:   gitlab.ErrNotFound,
		targetAddErr: map[int64]error{11: statusErr(http.StatusForbidden)},
	}

	report, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err != nil {
		t.Fatalf("expected one unmanageable project not to fail the sweep, got: %v", err)
	}

	if report.Targets != 2 || report.Skipped != 1 {
		t.Errorf("expected 2 hooked projects and 1 skipped, got %+v", report)
	}
}

func TestSyncHooks_StopsOnAnInstanceWideFailure(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := twoGroupInstance()
	write := &fakeHookManager{
		licenseErr: gitlab.ErrNotFound,
		addErr:     statusErr(http.StatusInternalServerError),
	}

	_, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err == nil {
		t.Fatal("expected a GitLab-wide failure to stop the sweep rather than skip every target")
	}
}
