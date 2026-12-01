package bootstrap

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

const testWebhookURL = "https://achievements.example.com/webhooks/gitlab"

// fakeTargetLister serves a canned instance layout to the sweep.
type fakeTargetLister struct {
	groups      []*gitlab.Group
	projects    []*gitlab.Project
	groupsErr   error
	projectsErr error
	groupsOpt   gitlab.ListGroupsOptions
	projectsOpt gitlab.ListProjectsOptions
}

func (f *fakeTargetLister) ListGroups(opt *gitlab.ListGroupsOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Group, error] {
	f.groupsOpt = *opt

	return func(yield func(*gitlab.Group, error) bool) {
		if f.groupsErr != nil {
			yield(nil, f.groupsErr)

			return
		}

		for _, group := range f.groups {
			if !yield(group, nil) {
				return
			}
		}
	}
}

func (f *fakeTargetLister) ListProjects(opt *gitlab.ListProjectsOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Project, error] {
	f.projectsOpt = *opt

	return func(yield func(*gitlab.Project, error) bool) {
		if f.projectsErr != nil {
			yield(nil, f.projectsErr)

			return
		}

		for _, project := range f.projects {
			if !yield(project, nil) {
				return
			}
		}
	}
}

// groupProject builds a project the sweep covers: one owned by a group.
// Projects in personal namespaces are out of scope on every tier.
func groupProject(id int64) *gitlab.Project {
	return &gitlab.Project{
		ID:        id,
		Namespace: &gitlab.ProjectNamespace{ID: 900 + id, Kind: "group"},
	}
}

// userProject builds a project in a personal namespace, which the sweep
// skips.
func userProject(id int64) *gitlab.Project {
	return &gitlab.Project{
		ID:        id,
		Namespace: &gitlab.ProjectNamespace{ID: 900 + id, Kind: "user"},
	}
}

// fakeHookManager stands in for the write client across all four hook
// APIs, plus the license lookup that decides which of them is used.
//
// Hooks are keyed by target so the fake can answer a Get the way GitLab
// does: a 404 for any ID it doesn't hold, which is how tests simulate an
// out-of-band deletion.
type fakeHookManager struct {
	license    *gitlab.License
	licenseErr error

	groupHooks   map[int64][]*gitlab.GroupHook
	projectHooks map[int64][]*gitlab.ProjectHook

	addErr          error
	editErr         error
	listErr         error
	deleteErr       error
	targetAddErr    map[int64]error
	targetDeleteErr map[int64]error

	addCalls     int
	editCalls    int
	listCalls    int
	deleteCalls  int
	licenseCalls int
	lastToken    string

	nextID int64
}

func (f *fakeHookManager) GetLicense(...gitlab.RequestOptionFunc) (*gitlab.License, error) {
	f.licenseCalls++

	if f.licenseErr != nil {
		return nil, f.licenseErr
	}

	return f.license, nil
}

func (f *fakeHookManager) ListGroupHooks(gid any, _ *gitlab.ListGroupHooksOptions, _ ...gitlab.RequestOptionFunc) ([]*gitlab.GroupHook, error) {
	f.listCalls++

	if f.listErr != nil {
		return nil, f.listErr
	}

	groupID, _ := gid.(int64)

	return f.groupHooks[groupID], nil
}

func (f *fakeHookManager) AddGroupHook(gid any, opt *gitlab.AddGroupHookOptions, _ ...gitlab.RequestOptionFunc) (*gitlab.GroupHook, error) {
	f.addCalls++

	groupID, _ := gid.(int64)

	if err := f.addError(groupID); err != nil {
		return nil, err
	}

	f.nextID++
	f.lastToken = *opt.Token

	hook := &gitlab.GroupHook{ID: f.nextID, URL: *opt.URL, GroupID: groupID}

	if f.groupHooks == nil {
		f.groupHooks = map[int64][]*gitlab.GroupHook{}
	}

	f.groupHooks[groupID] = append(f.groupHooks[groupID], hook)

	return hook, nil
}

// EditGroupHook mutates the hook in place, and reports gitlab.ErrNotFound
// when it no longer exists: the sweep issues its edit straight off a stored
// ID with no read first, so that 404 is the only thing telling it a hook was
// deleted out of band.
func (f *fakeHookManager) EditGroupHook(gid any, hook int64, opt *gitlab.EditGroupHookOptions, _ ...gitlab.RequestOptionFunc) (*gitlab.GroupHook, error) {
	f.editCalls++

	if f.editErr != nil {
		return nil, f.editErr
	}

	groupID, _ := gid.(int64)

	for _, existing := range f.groupHooks[groupID] {
		if existing.ID == hook {
			f.lastToken = *opt.Token
			existing.URL = *opt.URL
			existing.CustomWebhookTemplate = *opt.CustomWebhookTemplate

			return existing, nil
		}
	}

	return nil, gitlab.ErrNotFound
}

func (f *fakeHookManager) ListProjectHooks(pid any, _ *gitlab.ListProjectHooksOptions, _ ...gitlab.RequestOptionFunc) ([]*gitlab.ProjectHook, error) {
	f.listCalls++

	if f.listErr != nil {
		return nil, f.listErr
	}

	projectID, _ := pid.(int64)

	return f.projectHooks[projectID], nil
}

func (f *fakeHookManager) AddProjectHook(pid any, opt *gitlab.AddProjectHookOptions, _ ...gitlab.RequestOptionFunc) (*gitlab.ProjectHook, error) {
	f.addCalls++

	projectID, _ := pid.(int64)

	if err := f.addError(projectID); err != nil {
		return nil, err
	}

	f.nextID++
	f.lastToken = *opt.Token

	hook := &gitlab.ProjectHook{ID: f.nextID, URL: *opt.URL, ProjectID: projectID}

	if f.projectHooks == nil {
		f.projectHooks = map[int64][]*gitlab.ProjectHook{}
	}

	f.projectHooks[projectID] = append(f.projectHooks[projectID], hook)

	return hook, nil
}

func (f *fakeHookManager) EditProjectHook(pid any, hook int64, opt *gitlab.EditProjectHookOptions, _ ...gitlab.RequestOptionFunc) (*gitlab.ProjectHook, error) {
	f.editCalls++

	if f.editErr != nil {
		return nil, f.editErr
	}

	projectID, _ := pid.(int64)

	for _, existing := range f.projectHooks[projectID] {
		if existing.ID == hook {
			f.lastToken = *opt.Token
			existing.URL = *opt.URL
			existing.CustomWebhookTemplate = *opt.CustomWebhookTemplate

			return existing, nil
		}
	}

	return nil, gitlab.ErrNotFound
}

func (f *fakeHookManager) DeleteGroupCustomHeader(gid any, hook int64, key string, _ ...gitlab.RequestOptionFunc) error {
	groupID, _ := gid.(int64)

	for _, existing := range f.groupHooks[groupID] {
		if existing.ID == hook {
			existing.CustomHeaders = withoutHeader(existing.CustomHeaders, key)

			return nil
		}
	}

	return gitlab.ErrNotFound
}

func (f *fakeHookManager) DeleteProjectCustomHeader(pid any, hook int64, key string, _ ...gitlab.RequestOptionFunc) error {
	projectID, _ := pid.(int64)

	for _, existing := range f.projectHooks[projectID] {
		if existing.ID == hook {
			existing.CustomHeaders = withoutHeader(existing.CustomHeaders, key)

			return nil
		}
	}

	return gitlab.ErrNotFound
}

// withoutHeader drops the custom header named key.
func withoutHeader(headers []*gitlab.HookCustomHeader, key string) []*gitlab.HookCustomHeader {
	kept := make([]*gitlab.HookCustomHeader, 0, len(headers))

	for _, header := range headers {
		if header.Key != key {
			kept = append(kept, header)
		}
	}

	return kept
}

// DeleteGroupHook drops the hook, reporting gitlab.ErrNotFound when it
// isn't there, the way GitLab does for a hook already deleted out of band.
func (f *fakeHookManager) DeleteGroupHook(gid any, hook int64, _ ...gitlab.RequestOptionFunc) error {
	f.deleteCalls++

	groupID, _ := gid.(int64)

	if err := f.deleteError(groupID); err != nil {
		return err
	}

	remaining, found := withoutHook(f.groupHooks[groupID], hook, func(h *gitlab.GroupHook) int64 { return h.ID })
	if !found {
		return gitlab.ErrNotFound
	}

	f.groupHooks[groupID] = remaining

	return nil
}

func (f *fakeHookManager) DeleteProjectHook(pid any, hook int64, _ ...gitlab.RequestOptionFunc) error {
	f.deleteCalls++

	projectID, _ := pid.(int64)

	if err := f.deleteError(projectID); err != nil {
		return err
	}

	remaining, found := withoutHook(f.projectHooks[projectID], hook, func(h *gitlab.ProjectHook) int64 { return h.ID })
	if !found {
		return gitlab.ErrNotFound
	}

	f.projectHooks[projectID] = remaining

	return nil
}

// withoutHook removes the hook with the given ID from hooks, reporting
// whether it was there at all.
func withoutHook[T any](hooks []T, hookID int64, idOf func(T) int64) ([]T, bool) {
	for i, hook := range hooks {
		if idOf(hook) == hookID {
			return append(hooks[:i:i], hooks[i+1:]...), true
		}
	}

	return hooks, false
}

func (f *fakeHookManager) addError(targetID int64) error {
	if err := f.targetAddErr[targetID]; err != nil {
		return err
	}

	return f.addErr
}

func (f *fakeHookManager) deleteError(targetID int64) error {
	if err := f.targetDeleteErr[targetID]; err != nil {
		return err
	}

	return f.deleteErr
}

func statusErr(code int) error {
	return &gitlab.ErrorResponse{StatusCode: code, Message: http.StatusText(code)}
}

func hookCfg(scope config.HookScope) *config.Config {
	return &config.Config{HookScope: string(scope), WebhookSecret: "s3cr3t"}
}

// twoGroupInstance is a minimal instance: two top-level groups and three
// group-owned projects spread across them.
func twoGroupInstance() *fakeTargetLister {
	return &fakeTargetLister{
		groups:   []*gitlab.Group{{ID: 1}, {ID: 2}},
		projects: []*gitlab.Project{groupProject(10), groupProject(11), groupProject(20)},
	}
}

func TestSyncHooks_RegistersOneHookPerTopLevelGroupOnPaidTiers(t *testing.T) {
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
	conn := testConn(t)
	write := &fakeHookManager{licenseErr: statusErr(http.StatusInternalServerError)}

	_, err := syncHooks(t.Context(), twoGroupInstance(), write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err == nil {
		t.Fatal("expected a transient license failure to fail rather than silently pick a strategy")
	}
}

func TestSyncHooks_ExplicitScopeSkipsTheLicenseLookup(t *testing.T) {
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

func TestSyncHooks_IsIdempotentAcrossSweeps(t *testing.T) {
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

	storedID, found, err := loadHookID(conn, appdb.HookScopeGroup, 1)
	if err != nil || !found || storedID != 77 {
		t.Errorf("expected the adopted hook id to be persisted, got id=%d found=%v err=%v", storedID, found, err)
	}
}

func TestSyncHooks_LeavesUnrelatedHooksAlone(t *testing.T) {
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

// A group Owner or project Maintainer can give this app's hook a custom
// template, and GitLab then delivers their body with the stored secret.
// Every heal has to put the delivery shape back, not only the URL and
// events.
func TestSyncHooks_ClearsWhatAHookManagerAddedToTheDelivery(t *testing.T) {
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

func TestSyncHooks_StopsWhenGroupsCannotBeListed(t *testing.T) {
	conn := testConn(t)
	read := &fakeTargetLister{groupsErr: errors.New("gitlab unreachable")}
	write := &fakeHookManager{license: &gitlab.License{Plan: "premium"}}

	_, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err == nil {
		t.Fatal("expected an unlistable instance to fail rather than report an empty sweep as success")
	}
}

func TestSyncHooks_RegistersHooksOnTargetsCreatedSinceTheLastSweep(t *testing.T) {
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
	conn := testConn(t)
	read := &fakeTargetLister{groups: []*gitlab.Group{{ID: 1}}}
	write := &fakeHookManager{license: &gitlab.License{Plan: "premium"}}

	_, release, err := appdb.AcquireLease(t.Context(), conn, appdb.WebhooksLease, appdb.LeaseOptions{})
	if err != nil {
		t.Fatalf("failed to take the lease: %v", err)
	}

	defer release()

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	_, err = ReconcileWebhooks(ctx, read, write, conn, hookCfg(config.HookScopeAuto), testWebhookURL)
	if err == nil {
		t.Fatal("expected the sweep to wait on the held lease until its context ran out")
	}

	if write.addCalls != 0 {
		t.Errorf("expected no hook registered while another process holds the lease, got %d", write.addCalls)
	}
}

func TestSyncHooks_CoversProjectsOutsideTheAchievementsNamespace(t *testing.T) {
	conn := testConn(t)

	// The achievements namespace is only where the definitions live and are
	// awarded from. Activity happens everywhere, so hooks have to go
	// everywhere: a project unrelated to that namespace, and one in no group
	// the sweep ever lists, must still be hooked.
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
	conn := testConn(t)
	read := &fakeTargetLister{projectsErr: errors.New("gitlab unreachable")}
	write := &fakeHookManager{licenseErr: gitlab.ErrNotFound}

	_, err := syncHooks(t.Context(), read, write, conn, hookCfg(config.HookScopeProject), testWebhookURL)
	if err == nil {
		t.Fatal("expected an unlistable instance to fail rather than report an empty sweep as success")
	}
}

func TestSyncHooks_ProjectSweepWalksInAscendingIDOrder(t *testing.T) {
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
