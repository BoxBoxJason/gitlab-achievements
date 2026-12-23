package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"iter"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// hookRef is the little of a GitLab hook the recovery scan needs: enough to
// recognize one this app already owns, and to address it.
type hookRef struct {
	url string
	id  int64
}

// hookTarget is a group or project that webhooks are registered on.
type hookTarget interface {
	// scope names which kind of object this is, for the stored hook ID and
	// for log messages.
	scope() db.HookScope
	// id is the GitLab ID of the group or project.
	id() int64
	// list returns every hook currently registered on the target.
	list(ctx context.Context) ([]hookRef, error)
	// add registers a new hook and returns its ID.
	add(ctx context.Context, webhookURL, secret string) (int64, error)
	// edit re-applies the desired configuration to an existing hook and
	// returns its ID, wrapping gitlab.ErrNotFound when the hook is gone.
	edit(ctx context.Context, hookID int64, webhookURL, secret string) (int64, error)
	// remove deletes a hook, wrapping gitlab.ErrNotFound when it is
	// already gone.
	remove(ctx context.Context, hookID int64) error
}

// hookTargetFor builds the target a recorded hook is attached to.
func hookTargetFor(write hookManager, scope db.HookScope, targetID int64) hookTarget {
	if scope == db.HookScopeGroup {
		return &groupHookTarget{write: write, groupID: targetID}
	}

	return &projectHookTarget{write: write, projectID: targetID}
}

// hookTargets iterates what hooks of the given scope are registered on: every
// top-level group, or every group-owned project in ascending ID order.
// archived restricts them to archived or non-archived ones; nil lists both.
// Iteration stops after the first error.
func hookTargets(ctx context.Context, read hookTargetLister, write hookManager, scope db.HookScope, archived *bool) iter.Seq2[hookTarget, error] {
	if scope == db.HookScopeGroup {
		return groupTargets(ctx, read, write, archived)
	}

	return projectTargets(ctx, read, write, archived)
}

// groupTargets iterates the instance's top-level groups.
func groupTargets(ctx context.Context, read hookTargetLister, write hookManager, archived *bool) iter.Seq2[hookTarget, error] {
	opt := &gitlab.ListGroupsOptions{
		ListOptions:  gitlab.ListOptions{Pagination: keysetPagination, PerPage: hookPageSize},
		TopLevelOnly: new(true),
		AllAvailable: new(true),
		Archived:     archived,
	}

	return func(yield func(hookTarget, error) bool) {
		for group, err := range read.ListGroups(opt, gitlab.WithContext(ctx)) {
			if err != nil {
				yield(nil, fmt.Errorf("failed to list top-level groups: %w", err))

				return
			}

			if !yield(&groupHookTarget{write: write, groupID: group.ID}, nil) {
				return
			}
		}
	}
}

// projectTargets iterates the instance's group-owned projects.
func projectTargets(ctx context.Context, read hookTargetLister, write hookManager, archived *bool) iter.Seq2[hookTarget, error] {
	opt := &gitlab.ListProjectsOptions{
		ListOptions: gitlab.ListOptions{Pagination: keysetPagination, PerPage: hookPageSize, OrderBy: "id", Sort: "asc"},
		Archived:    archived,
		Simple:      new(true),
	}

	return func(yield func(hookTarget, error) bool) {
		for project, err := range read.ListProjects(opt, gitlab.WithContext(ctx)) {
			if err != nil {
				yield(nil, fmt.Errorf("failed to list projects: %w", err))

				return
			}

			if !gitlabclient.ProjectOwnedByGroup(project) {
				continue
			}

			if !yield(&projectHookTarget{write: write, projectID: project.ID}, nil) {
				return
			}
		}
	}
}

// groupHookTarget registers this app's hook on one top-level group, which
// covers every project in that group and its subgroups.
type groupHookTarget struct {
	write   groupHookManager
	groupID int64
}

func (*groupHookTarget) scope() db.HookScope { return db.HookScopeGroup }

func (t *groupHookTarget) id() int64 { return t.groupID }

func (t *groupHookTarget) list(ctx context.Context) ([]hookRef, error) {
	hooks, err := t.write.ListGroupHooks(t.groupID, &gitlab.ListGroupHooksOptions{
		ListOptions: gitlab.ListOptions{PerPage: hookPageSize},
	}, gitlab.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("group %d: %w", t.groupID, err)
	}

	refs := make([]hookRef, 0, len(hooks))
	for _, hook := range hooks {
		refs = append(refs, hookRef{id: hook.ID, url: hook.URL})
	}

	return refs, nil
}

func (t *groupHookTarget) add(ctx context.Context, webhookURL, secret string) (int64, error) {
	hook, err := t.write.AddGroupHook(t.groupID, addGroupHookOptions(webhookURL, secret), gitlab.WithContext(ctx))
	if err != nil {
		return 0, fmt.Errorf("group %d: %w", t.groupID, err)
	}

	return hook.ID, nil
}

func (t *groupHookTarget) edit(ctx context.Context, hookID int64, webhookURL, secret string) (int64, error) {
	hook, err := t.write.EditGroupHook(t.groupID, hookID, editGroupHookOptions(webhookURL, secret), gitlab.WithContext(ctx))
	if err != nil {
		return 0, fmt.Errorf("group %d: %w", t.groupID, err)
	}

	err = clearCustomHeaders(t, hook.ID, hook.CustomHeaders, func(key string) error {
		return t.write.DeleteGroupCustomHeader(t.groupID, hook.ID, key, gitlab.WithContext(ctx))
	})
	if err != nil {
		return 0, fmt.Errorf("group %d hook %d: %w", t.groupID, hook.ID, err)
	}

	return hook.ID, nil
}

func (t *groupHookTarget) remove(ctx context.Context, hookID int64) error {
	err := t.write.DeleteGroupHook(t.groupID, hookID, gitlab.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("group %d: %w", t.groupID, err)
	}

	return nil
}

// clearCustomHeaders deletes every custom header a hook carries, one call
// each, and logs a warning when there are any.
func clearCustomHeaders(target hookTarget, hookID int64, headers []*gitlab.HookCustomHeader, remove func(key string) error) error {
	for _, header := range headers {
		if header == nil || header.Key == "" {
			continue
		}

		zap.L().Warn("removing a custom header someone added to this app's webhook",
			zap.String("scope", string(target.scope())),
			zap.Int64("target_id", target.id()),
			zap.Int64("hook_id", hookID),
			zap.String("header", header.Key),
		)

		err := remove(header.Key)
		if err != nil && !errors.Is(err, gitlab.ErrNotFound) {
			return fmt.Errorf("failed to remove custom header %q: %w", header.Key, err)
		}
	}

	return nil
}

// projectHookTarget registers this app's hook on a single project, the
// fallback for instances where group webhooks are unavailable.
type projectHookTarget struct {
	write     projectHookManager
	projectID int64
}

func (*projectHookTarget) scope() db.HookScope { return db.HookScopeProject }

func (t *projectHookTarget) id() int64 { return t.projectID }

func (t *projectHookTarget) list(ctx context.Context) ([]hookRef, error) {
	hooks, err := t.write.ListProjectHooks(t.projectID, &gitlab.ListProjectHooksOptions{
		ListOptions: gitlab.ListOptions{PerPage: hookPageSize},
	}, gitlab.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("project %d: %w", t.projectID, err)
	}

	refs := make([]hookRef, 0, len(hooks))
	for _, hook := range hooks {
		refs = append(refs, hookRef{id: hook.ID, url: hook.URL})
	}

	return refs, nil
}

func (t *projectHookTarget) add(ctx context.Context, webhookURL, secret string) (int64, error) {
	hook, err := t.write.AddProjectHook(t.projectID, addProjectHookOptions(webhookURL, secret), gitlab.WithContext(ctx))
	if err != nil {
		return 0, fmt.Errorf("project %d: %w", t.projectID, err)
	}

	return hook.ID, nil
}

func (t *projectHookTarget) edit(ctx context.Context, hookID int64, webhookURL, secret string) (int64, error) {
	hook, err := t.write.EditProjectHook(t.projectID, hookID, editProjectHookOptions(webhookURL, secret), gitlab.WithContext(ctx))
	if err != nil {
		return 0, fmt.Errorf("project %d: %w", t.projectID, err)
	}

	err = clearCustomHeaders(t, hook.ID, hook.CustomHeaders, func(key string) error {
		return t.write.DeleteProjectCustomHeader(t.projectID, hook.ID, key, gitlab.WithContext(ctx))
	})
	if err != nil {
		return 0, fmt.Errorf("project %d hook %d: %w", t.projectID, hook.ID, err)
	}

	return hook.ID, nil
}

func (t *projectHookTarget) remove(ctx context.Context, hookID int64) error {
	err := t.write.DeleteProjectHook(t.projectID, hookID, gitlab.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("project %d: %w", t.projectID, err)
	}

	return nil
}
