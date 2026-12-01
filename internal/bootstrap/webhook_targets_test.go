package bootstrap

import (
	"context"
	"errors"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func TestSyncHooks_StopsWhenGroupsCannotBeListed(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := &fakeTargetLister{groupsErr: errors.New("gitlab unreachable")}
	write := &fakeHookManager{license: &gitlab.License{Plan: "premium"}}

	_, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err == nil {
		t.Fatal("expected an unlistable instance to fail rather than report an empty sweep as success")
	}
}

func TestSyncHooks_RegistersHooksOnTargetsCreatedSinceTheLastSweep(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := &fakeTargetLister{groups: []*gitlab.Group{{ID: 1}}}
	write := &fakeHookManager{license: &gitlab.License{Plan: "premium"}}

	_, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	// Nothing tells this app a group was created, so one that appears later
	// is only picked up by the next sweep.
	read.groups = append(read.groups, &gitlab.Group{ID: 2})

	report, err := ReconcileWebhooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Created != 1 || report.Targets != 2 {
		t.Errorf("expected the new group to be hooked by the next sweep, got %+v", report)
	}
}

// The server's startup sweep now runs alongside whatever other process
// shares the database, so two of them must never sweep at once: each would
// read "no hook stored" for the same target and register it twice.
func TestReconcileWebhooks_WaitsForTheWebhooksLease(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := &fakeTargetLister{groups: []*gitlab.Group{{ID: 1}}}
	write := &fakeHookManager{license: &gitlab.License{Plan: "premium"}}

	_, release, err := appdb.AcquireLease(t.Context(), conn, appdb.WebhooksLease, appdb.LeaseOptions{})
	if err != nil {
		t.Fatalf("failed to take the lease: %v", err)
	}

	t.Cleanup(release)

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	t.Cleanup(cancel)

	_, err = ReconcileWebhooks(ctx, read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err == nil {
		t.Fatal("expected the sweep to wait on the held lease until its context ran out")
	}

	if write.addCalls != 0 {
		t.Errorf("expected no hook registered while another process holds the lease, got %d", write.addCalls)
	}
}

func TestSyncHooks_CoversProjectsOutsideTheAchievementsNamespace(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	// Hooks cover projects outside the achievements namespace.
	read := &fakeTargetLister{
		groups:   []*gitlab.Group{{ID: 1}},
		projects: []*gitlab.Project{groupProject(10), groupProject(4242)},
	}
	write := &fakeHookManager{licenseErr: gitlab.ErrNotFound}

	report, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeProject), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Targets != 2 {
		t.Errorf("expected every project on the instance to be hooked, got %+v", report)
	}

	for _, projectID := range []int64{10, 4242} {
		if len(write.projectHooks[projectID]) == 0 {
			t.Errorf("expected project %d to be hooked", projectID)
		}
	}
}

func TestSyncHooks_SkipsProjectsInPersonalNamespaces(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := &fakeTargetLister{
		projects: []*gitlab.Project{groupProject(10), userProject(11)},
	}
	write := &fakeHookManager{licenseErr: gitlab.ErrNotFound}

	report, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeProject), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Targets != 1 {
		t.Errorf("expected the personal-namespace project to be passed over, got %+v", report)
	}

	if len(write.projectHooks[11]) != 0 {
		t.Error("expected no hook on a project a group hook could never reach")
	}
}

func TestSyncHooks_SkipsProjectsWithNoNamespaceReported(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := &fakeTargetLister{projects: []*gitlab.Project{{ID: 10}}}
	write := &fakeHookManager{licenseErr: gitlab.ErrNotFound}

	_, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeProject), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	// Registering a hook is a write; a project whose namespace GitLab didn't
	// report is left alone rather than assumed group-owned.
	if len(write.projectHooks) != 0 {
		t.Errorf("expected no hook on a project with no namespace, got %d", len(write.projectHooks))
	}
}

func TestSyncHooks_StopsWhenProjectsCannotBeListed(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := &fakeTargetLister{projectsErr: errors.New("gitlab unreachable")}
	write := &fakeHookManager{licenseErr: gitlab.ErrNotFound}

	_, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeProject), testWebhookURL)
	if err == nil {
		t.Fatal("expected an unlistable instance to fail rather than report an empty sweep as success")
	}
}

func TestSyncHooks_ProjectSweepWalksInAscendingIDOrder(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := &fakeTargetLister{projects: []*gitlab.Project{groupProject(10)}}
	write := &fakeHookManager{licenseErr: gitlab.ErrNotFound}

	_, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeProject), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	opt := read.projectsOpt.ListOptions
	if opt.OrderBy != "id" || opt.Sort != "asc" || opt.Pagination != keysetPagination {
		t.Errorf("expected a keyset walk in ascending id order, matching the backfill's, got %+v", opt)
	}
}

func TestSyncHooks_ProjectSweepSkipsArchivedProjects(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := &fakeTargetLister{projects: []*gitlab.Project{groupProject(10)}}
	write := &fakeHookManager{licenseErr: gitlab.ErrNotFound}

	_, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeProject), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if read.projectsOpt.Archived == nil || *read.projectsOpt.Archived {
		t.Errorf("expected the project lookup to exclude archived projects, got Archived=%v", read.projectsOpt.Archived)
	}
}

func TestSyncHooks_GroupSweepSkipsArchivedGroups(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := twoGroupInstance()
	write := &fakeHookManager{license: &gitlab.License{Plan: "premium"}}

	_, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeGroup), testWebhookURL)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if read.groupsOpt.Archived == nil || *read.groupsOpt.Archived {
		t.Errorf("expected the group lookup to exclude archived groups, got Archived=%v", read.groupsOpt.Archived)
	}
}
