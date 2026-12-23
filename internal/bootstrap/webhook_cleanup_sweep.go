package bootstrap

import (
	"context"
	"fmt"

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
		for target, listErr := range hookTargets(ctx, c.read, c.write, scope, nil) {
			if listErr != nil {
				return listErr
			}

			err = c.sweepTarget(ctx, target)
			if err != nil {
				return err
			}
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
