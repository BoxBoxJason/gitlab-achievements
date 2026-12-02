package bootstrap

import (
	"context"
	"fmt"

	"go.uber.org/zap"
	"golang.org/x/time/rate"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// CleanupOptions tunes how thorough RemoveWebhooks is, and whether it
// actually removes anything.
type CleanupOptions struct {
	// Sweep also deletes hooks pointing at this app's URL that were not
	// recorded, enumerating every group or project on the instance.
	Sweep bool
	// DryRun reports what would be removed without calling GitLab or
	// touching the recorded hooks.
	DryRun bool
}

// CleanupReport summarizes what a removal pass did.
type CleanupReport struct {
	// SweptScopes names the scopes the instance sweep walked, and is empty
	// unless CleanupOptions.Sweep was set.
	SweptScopes []db.HookScope
	// Deleted counts hooks removed from GitLab.
	Deleted int
	// AlreadyGone counts recorded hooks GitLab no longer has.
	AlreadyGone int
	// Skipped counts hooks the token may not remove. Their rows are kept.
	Skipped int
	// Swept counts the groups or projects the instance sweep enumerated.
	Swept int
}

// RemoveWebhooks deletes the event ingestion webhooks this app registered,
// using the db.RegisteredHook rows, which are dropped as their hooks are
// deleted so an interrupted run can be resumed. A running server registers
// the hooks again on its next sweep.
//
// A real removal holds db.WebhooksLease; a dry run does not wait for it.
func RemoveWebhooks(
	ctx context.Context,
	read hookTargetLister,
	write hookManager,
	conn *gorm.DB,
	cfg *config.Config,
	webhookURL string,
	opts CleanupOptions,
) (CleanupReport, error) {
	if !opts.DryRun {
		held, release, err := db.AcquireLease(ctx, conn, db.WebhooksLease, db.LeaseOptions{})
		if err != nil {
			return CleanupReport{}, fmt.Errorf("failed to acquire the webhooks lease: %w", err)
		}

		defer release()

		ctx = held
	}

	cleanup := &hookCleanup{
		read:       read,
		write:      write,
		conn:       conn,
		webhookURL: webhookURL,
		limiter:    sweepLimiter(cfg.HookRate),
		dryRun:     opts.DryRun,
	}

	err := cleanup.removeRecorded(ctx)
	if err != nil {
		return CleanupReport{}, err
	}

	if opts.Sweep {
		err = cleanup.sweepInstance(ctx, config.HookScope(cfg.HookScope))
		if err != nil {
			return CleanupReport{}, err
		}
	}

	return cleanup.report, nil
}

// hookCleanup carries the state one removal pass threads through its work.
type hookCleanup struct {
	read       hookTargetLister
	write      hookManager
	conn       *gorm.DB
	limiter    *rate.Limiter
	webhookURL string
	report     CleanupReport
	dryRun     bool
}

// removeRecorded deletes every hook this app recorded registering, walking
// the rows in batches.
func (c *hookCleanup) removeRecorded(ctx context.Context) error {
	var batch []db.RegisteredHook

	err := c.conn.WithContext(ctx).
		Model(&db.RegisteredHook{}).
		FindInBatches(&batch, hookPageSize, func(_ *gorm.DB, _ int) error {
			for _, recorded := range batch {
				target := hookTargetFor(c.write, recorded.Scope, recorded.TargetID)

				paceErr := paceSweep(ctx, c.limiter)
				if paceErr != nil {
					return paceErr
				}

				removeErr := c.removeHook(ctx, target, recorded.HookID)
				if removeErr != nil {
					return removeErr
				}
			}

			return nil
		}).Error
	if err != nil {
		return fmt.Errorf("failed to remove the recorded hooks: %w", err)
	}

	return nil
}

// removeHook deletes one hook and its row. A hook already gone counts as
// removed; one the token may not delete is skipped with its row kept.
func (c *hookCleanup) removeHook(ctx context.Context, target hookTarget, hookID int64) error {
	if c.dryRun {
		c.report.Deleted++

		zap.L().Info("would remove hook",
			zap.String("scope", string(target.scope())),
			zap.Int64("target_id", target.id()),
			zap.Int64("hook_id", hookID),
		)

		return nil
	}

	err := target.remove(ctx, hookID)

	switch {
	case err == nil:
		c.report.Deleted++
	case gitlabclient.IsNotFound(err):
		c.report.AlreadyGone++
	default:
		return c.handleTargetError(target, err)
	}

	return c.forget(target)
}

// forget drops the record of a hook that is no longer on GitLab.
func (c *hookCleanup) forget(target hookTarget) error {
	err := c.conn.
		Where("scope = ? AND target_id = ?", target.scope(), target.id()).
		Delete(&db.RegisteredHook{}).Error
	if err != nil {
		return fmt.Errorf("failed to forget the %s %d hook: %w", target.scope(), target.id(), err)
	}

	return nil
}

// handleTargetError skips the target on a not-found or permission error,
// and returns any other error.
func (c *hookCleanup) handleTargetError(target hookTarget, err error) error {
	if !gitlabclient.IsPermissionError(err) {
		return fmt.Errorf("failed to remove %s %d hook: %w", target.scope(), target.id(), err)
	}

	zap.L().Warn("leaving behind a hook this app cannot remove",
		zap.String("scope", string(target.scope())),
		zap.Int64("target_id", target.id()),
		zap.Error(err),
	)

	c.report.Skipped++

	return nil
}
