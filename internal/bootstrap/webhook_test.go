package bootstrap

import (
	"net/http"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func TestSyncHooks_RegistersOneHookPerTopLevelGroupOnPaidTiers(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := twoGroupInstance()
	write := &fakeHookManager{license: &gitlab.License{Plan: "premium"}}

	report, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Scope != appdb.HookScopeGroup {
		t.Errorf("expected a premium instance to use group hooks, got %q", report.Scope)
	}

	if report.Targets != 2 || report.Created != 2 {
		t.Errorf("expected one hook per top-level group, got %+v", report)
	}

	// The projects inside those groups must not also be hooked: the group
	// hook already covers them, and a second hook would double every event.
	if len(write.projectHooks) != 0 {
		t.Errorf("expected no project hooks alongside the group ones, got %d", len(write.projectHooks))
	}

	if !*read.groupsOpt.TopLevelOnly {
		t.Error("expected only top-level groups to be listed, since a group hook covers the whole subtree")
	}
}

func TestSyncHooks_RegistersOneHookPerProjectOnFreeTiers(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := twoGroupInstance()
	write := &fakeHookManager{licenseErr: gitlab.ErrNotFound}

	report, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Scope != appdb.HookScopeProject {
		t.Errorf("expected an instance with no license to fall back to project hooks, got %q", report.Scope)
	}

	if report.Targets != 3 || report.Created != 3 {
		t.Errorf("expected one hook per project on the instance, got %+v", report)
	}

	if len(write.groupHooks) != 0 {
		t.Errorf("expected no group hooks on an instance that can't have them, got %d", len(write.groupHooks))
	}

	// Hooks follow activity, which happens instance-wide, so the sweep walks
	// projects directly rather than descending from any particular group.
	if read.groupsOpt.TopLevelOnly != nil {
		t.Error("expected the project sweep not to enumerate groups at all")
	}
}

func TestSyncHooks_FreeTierIsWhatAnInaccessibleLicenseFallsBackTo(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeHookManager{licenseErr: statusErr(http.StatusForbidden)}

	report, err := syncHooks(t.Context(), &fakeTargetLister{}, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err != nil {
		t.Fatalf("expected a token that can't read the license to fall back rather than fail, got: %v", err)
	}

	if report.Scope != appdb.HookScopeProject {
		t.Errorf("expected project hooks when the tier can't be established, got %q", report.Scope)
	}
}

func TestSyncHooks_TransientLicenseFailureStopsTheSweep(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeHookManager{licenseErr: statusErr(http.StatusInternalServerError)}

	_, err := syncHooks(t.Context(), twoGroupInstance(), write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err == nil {
		t.Fatal("expected a transient license failure to fail rather than silently pick a strategy")
	}
}

func TestSyncHooks_ExplicitScopeSkipsTheLicenseLookup(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	write := &fakeHookManager{license: &gitlab.License{Plan: "ultimate"}}

	report, err := syncHooks(t.Context(), twoGroupInstance(), write, conn, hookCfg(config.HookScopeProject), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Scope != appdb.HookScopeProject {
		t.Errorf("expected the configured scope to win over the license, got %q", report.Scope)
	}

	if write.licenseCalls != 0 {
		t.Errorf("expected no license lookup when the scope is configured, got %d", write.licenseCalls)
	}
}
