package bootstrap

import (
	"context"
	"fmt"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// sweepInstance walks the instance looking for hooks pointing at this app's
// URL that removeRecorded had no record of, and removes those too.
func (c *hookCleanup) sweepInstance(ctx context.Context, configured config.HookScope) error {
	scopes, err := c.cleanupScopes(ctx, configured)
	if err != nil {
		return err
	}

	c.report.SweptScopes = scopes

	for _, scope := range scopes {
		if scope == db.HookScopeGroup {
			err = c.sweepGroups(ctx)
		} else {
			err = c.sweepProjects(ctx)
		}

		if err != nil {
			return err
		}
	}

	return nil
}

// cleanupScopes decides which kinds of target the sweep visits: the
// configured scope, or under auto both, project hooks only when group hooks
// are unavailable.
func (c *hookCleanup) cleanupScopes(ctx context.Context, configured config.HookScope) ([]db.HookScope, error) {
	resolved, err := resolveHookScope(ctx, c.write, configured)
	if err != nil {
		return nil, err
	}

	if configured != config.HookScopeAuto {
		return []db.HookScope{resolved}, nil
	}

	if resolved == db.HookScopeGroup {
		return []db.HookScope{db.HookScopeGroup, db.HookScopeProject}, nil
	}

	return []db.HookScope{db.HookScopeProject}, nil
}

// sweepGroups looks for leftover hooks on every top-level group, the same
// set syncGroups registers them on.
func (c *hookCleanup) sweepGroups(ctx context.Context) error {
	opt := &gitlab.ListGroupsOptions{
		ListOptions:  gitlab.ListOptions{Pagination: keysetPagination, PerPage: hookPageSize},
		TopLevelOnly: new(true),
		AllAvailable: new(true),
	}

	for group, err := range c.read.ListGroups(opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list top-level groups: %w", err)
		}

		err = c.sweepTarget(ctx, &groupHookTarget{write: c.write, groupID: group.ID})
		if err != nil {
			return err
		}
	}

	return nil
}

// sweepProjects looks for leftover hooks on every project syncProjects
// would have registered one on.
func (c *hookCleanup) sweepProjects(ctx context.Context) error {
	opt := &gitlab.ListProjectsOptions{
		ListOptions: gitlab.ListOptions{
			Pagination: keysetPagination,
			PerPage:    hookPageSize,
			OrderBy:    "id",
			Sort:       "asc",
		},
		Simple: new(true),
	}

	for project, err := range c.read.ListProjects(opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list projects: %w", err)
		}

		if !gitlabclient.ProjectOwnedByGroup(project) {
			continue
		}

		err = c.sweepTarget(ctx, &projectHookTarget{write: c.write, projectID: project.ID})
		if err != nil {
			return err
		}
	}

	return nil
}

// sweepTarget removes every hook on one target that points at this app's
// URL.
func (c *hookCleanup) sweepTarget(ctx context.Context, target hookTarget) error {
	err := paceSweep(ctx, c.limiter)
	if err != nil {
		return err
	}

	c.report.Swept++

	existing, err := target.list(ctx)
	if err != nil {
		// A target that vanished between being enumerated and being read
		// took its hooks with it, which is the outcome this wants anyway.
		if gitlabclient.IsNotFound(err) {
			return nil
		}

		return c.handleTargetError(target, fmt.Errorf("failed to list hooks: %w", err))
	}

	for _, hook := range existing {
		if hook.url != c.webhookURL {
			continue
		}

		err = c.removeHook(ctx, target, hook.id)
		if err != nil {
			return err
		}
	}

	return nil
}
