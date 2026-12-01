package bootstrap

import (
	"context"
	"fmt"
	"iter"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

const (
	gitlabAchievementsWebhookName = "gitlab-achievements"

	// hookPageSize is how many records each group or project listing page
	// carries.
	hookPageSize = 100
	// keysetPagination asks GitLab for keyset pagination, which stays cheap
	// arbitrarily deep into a collection where offset pagination degrades.
	keysetPagination = "keyset"
	// hookSweepBurst is the sweep rate limiter's burst.
	hookSweepBurst = 10
)

// paidPlans are the license plans with group webhooks.
//
//nolint:gochecknoglobals // a package-level lookup table, read-only after init
var paidPlans = map[string]bool{
	"premium":  true,
	"ultimate": true,
}

// hookTargetLister is the subset of gitlabclient.ReadClient hook
// synchronization needs to enumerate what to register hooks on.
type hookTargetLister interface {
	ListGroups(opt *gitlab.ListGroupsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Group, error]
	ListProjects(opt *gitlab.ListProjectsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Project, error]
}

// licenseReader reports the instance's license, which decides whether group
// webhooks are available.
type licenseReader interface {
	GetLicense(options ...gitlab.RequestOptionFunc) (*gitlab.License, error)
}

// groupHookManager is the subset of gitlabclient.WriteClient group hook
// synchronization needs.
type groupHookManager interface {
	ListGroupHooks(gid any, opt *gitlab.ListGroupHooksOptions, options ...gitlab.RequestOptionFunc) ([]*gitlab.GroupHook, error)
	AddGroupHook(gid any, opt *gitlab.AddGroupHookOptions, options ...gitlab.RequestOptionFunc) (*gitlab.GroupHook, error)
	EditGroupHook(gid any, hook int64, opt *gitlab.EditGroupHookOptions, options ...gitlab.RequestOptionFunc) (*gitlab.GroupHook, error)
	DeleteGroupCustomHeader(gid any, hook int64, key string, options ...gitlab.RequestOptionFunc) error
	DeleteGroupHook(gid any, hook int64, options ...gitlab.RequestOptionFunc) error
}

// projectHookManager is the subset of gitlabclient.WriteClient project hook
// synchronization needs.
type projectHookManager interface {
	ListProjectHooks(pid any, opt *gitlab.ListProjectHooksOptions, options ...gitlab.RequestOptionFunc) ([]*gitlab.ProjectHook, error)
	AddProjectHook(pid any, opt *gitlab.AddProjectHookOptions, options ...gitlab.RequestOptionFunc) (*gitlab.ProjectHook, error)
	EditProjectHook(pid any, hook int64, opt *gitlab.EditProjectHookOptions, options ...gitlab.RequestOptionFunc) (*gitlab.ProjectHook, error)
	DeleteProjectCustomHeader(pid any, hook int64, key string, options ...gitlab.RequestOptionFunc) error
	DeleteProjectHook(pid any, hook int64, options ...gitlab.RequestOptionFunc) error
}

// hookManager is everything hook synchronization needs from the write
// client.
type hookManager interface {
	licenseReader
	groupHookManager
	projectHookManager
}

// WebhookReport summarizes what a hook synchronization pass did.
type WebhookReport struct {
	// Scope is the strategy that was actually used, which for the default
	// "auto" configuration is whichever one the instance's license allows.
	Scope db.HookScope
	// Targets counts groups (or projects) whose hook is now registered and
	// carries the desired configuration.
	Targets int
	// Created counts hooks that did not exist and were registered.
	Created int
	// Updated counts hooks that already existed and had their configuration
	// re-applied.
	Updated int
	// Skipped counts targets passed over because this app cannot manage
	// hooks on them, or that vanished mid-sweep.
	Skipped int
}

// ReconcileWebhooks registers the event ingestion webhooks on every group
// or project (see syncHooks) and heals altered or deleted ones. webhookURL
// is the URL GitLab delivers events to. It enumerates every target on each
// call, paced by the hook rate. Sweeps are serialized by db.WebhooksLease.
func ReconcileWebhooks(
	ctx context.Context,
	read hookTargetLister,
	write hookManager,
	conn *gorm.DB,
	cfg *config.Config,
	webhookURL string,
) (WebhookReport, error) {
	ctx, release, err := db.AcquireLease(ctx, conn, db.WebhooksLease, db.LeaseOptions{})
	if err != nil {
		return WebhookReport{}, fmt.Errorf("failed to acquire the webhooks lease: %w", err)
	}

	defer release()

	return syncHooks(ctx, read, write, conn, cfg, webhookURL)
}

// syncHooks registers the ingestion webhooks across the instance: one per
// top-level group, or one per group-owned project, depending on the
// resolved scope. Targets that cannot be managed are skipped.
func syncHooks(
	ctx context.Context,
	read hookTargetLister,
	write hookManager,
	conn *gorm.DB,
	cfg *config.Config,
	webhookURL string,
) (WebhookReport, error) {
	scope, err := resolveHookScope(ctx, write, config.HookScope(cfg.HookScope))
	if err != nil {
		return WebhookReport{}, err
	}

	sync := &hookSync{
		read:       read,
		write:      write,
		conn:       conn,
		webhookURL: webhookURL,
		secret:     cfg.WebhookSecret,
		limiter:    sweepLimiter(cfg.HookRate),
		report:     WebhookReport{Scope: scope},
	}

	err = sync.run(ctx, scope)
	if err != nil {
		return WebhookReport{}, err
	}

	return sync.report, nil
}

// resolveHookScope decides which kind of hook to register. A configured
// scope is used as is. Otherwise group hooks are used on paid plans, and
// project hooks when the license is not paid or cannot be read.
func resolveHookScope(ctx context.Context, write licenseReader, configured config.HookScope) (db.HookScope, error) {
	switch configured {
	case config.HookScopeGroup:
		return db.HookScopeGroup, nil
	case config.HookScopeProject:
		return db.HookScopeProject, nil
	case config.HookScopeAuto:
	default:
		return "", fmt.Errorf("unknown hook scope %q", configured)
	}

	license, err := write.GetLicense(gitlab.WithContext(ctx))
	if err != nil {
		if gitlabclient.IsNotFound(err) || gitlabclient.IsPermissionError(err) {
			return db.HookScopeProject, nil
		}

		return "", fmt.Errorf("failed to determine instance license, pass --hook-scope to select a webhook strategy explicitly: %w", err)
	}

	if license != nil && paidPlans[license.Plan] {
		return db.HookScopeGroup, nil
	}

	return db.HookScopeProject, nil
}
