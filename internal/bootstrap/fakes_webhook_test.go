package bootstrap

import (
	"net/http"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
)

const testWebhookURL = "https://achievements.example.com/webhooks/gitlab"

// fakeHookManager stands in for the write client's hook and license
// APIs. Unknown hook IDs answer 404.
type fakeHookManager struct {
	editErr         error
	licenseErr      error
	deleteErr       error
	listErr         error
	addErr          error
	targetAddErr    map[int64]error
	projectHooks    map[int64][]*gitlab.ProjectHook
	groupHooks      map[int64][]*gitlab.GroupHook
	license         *gitlab.License
	targetDeleteErr map[int64]error
	lastToken       string
	addCalls        int
	editCalls       int
	listCalls       int
	deleteCalls     int
	licenseCalls    int
	nextID          int64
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

	groupID := asInt64(gid)

	return f.groupHooks[groupID], nil
}

func (f *fakeHookManager) AddGroupHook(gid any, opt *gitlab.AddGroupHookOptions, _ ...gitlab.RequestOptionFunc) (*gitlab.GroupHook, error) {
	f.addCalls++

	groupID := asInt64(gid)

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

// EditGroupHook mutates the hook in place, and answers gitlab.ErrNotFound
// when it does not exist.
func (f *fakeHookManager) EditGroupHook(gid any, hook int64, opt *gitlab.EditGroupHookOptions, _ ...gitlab.RequestOptionFunc) (*gitlab.GroupHook, error) {
	f.editCalls++

	if f.editErr != nil {
		return nil, f.editErr
	}

	groupID := asInt64(gid)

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

	projectID := asInt64(pid)

	return f.projectHooks[projectID], nil
}

func (f *fakeHookManager) AddProjectHook(pid any, opt *gitlab.AddProjectHookOptions, _ ...gitlab.RequestOptionFunc) (*gitlab.ProjectHook, error) {
	f.addCalls++

	projectID := asInt64(pid)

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

	projectID := asInt64(pid)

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
	groupID := asInt64(gid)

	for _, existing := range f.groupHooks[groupID] {
		if existing.ID == hook {
			existing.CustomHeaders = withoutHeader(existing.CustomHeaders, key)

			return nil
		}
	}

	return gitlab.ErrNotFound
}

func (f *fakeHookManager) DeleteProjectCustomHeader(pid any, hook int64, key string, _ ...gitlab.RequestOptionFunc) error {
	projectID := asInt64(pid)

	for _, existing := range f.projectHooks[projectID] {
		if existing.ID == hook {
			existing.CustomHeaders = withoutHeader(existing.CustomHeaders, key)

			return nil
		}
	}

	return gitlab.ErrNotFound
}

// DeleteGroupHook drops the hook, reporting gitlab.ErrNotFound when it
// isn't there, the way GitLab does for a hook already deleted out of band.
func (f *fakeHookManager) DeleteGroupHook(gid any, hook int64, _ ...gitlab.RequestOptionFunc) error {
	f.deleteCalls++

	groupID := asInt64(gid)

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

	projectID := asInt64(pid)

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
