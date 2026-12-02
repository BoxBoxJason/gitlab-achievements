package cmd

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/api"
	"github.com/boxboxjason/gitlab-achievements/internal/bootstrap"
	"github.com/boxboxjason/gitlab-achievements/internal/config"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
	"github.com/boxboxjason/gitlab-achievements/internal/scheduler"
)

// startSessionPruning periodically deletes expired sessions, when GitLab
// authentication is enabled.
func startSessionPruning(ctx context.Context, jobs *sync.WaitGroup, cfg *config.Config, readAPI *api.API) {
	if cfg.AuthMode() != config.APIAuthGitLab {
		return
	}

	prune := metrics.Job("session_prune", func(ctx context.Context) error {
		pruned, err := readAPI.PruneSessions(ctx)
		if err != nil {
			return fmt.Errorf("session pruning failed: %w", err)
		}

		if pruned > 0 {
			zap.L().Info("pruned expired api sessions", zap.Int64("sessions", pruned))
		}

		return nil
	})

	jobs.Go(func() {
		scheduler.Every(ctx, api.PruneInterval, prune, func(err error) {
			zap.L().Error("session pruning failed", zap.Error(err))
		})
	})
}

// startWebhookSync runs the webhook sweep at once, then every
// webhookReconcileInterval, until ctx is cancelled. Failures are logged,
// and the webhooks_live metric is set after the first successful sweep.
func startWebhookSync(
	ctx context.Context,
	jobs *sync.WaitGroup,
	cfg *config.Config,
	conn *gorm.DB,
	readClient *gitlabclient.ReadClient,
	writeClient *gitlabclient.WriteClient,
	webhookURL string,
	liveFrom time.Time,
) {
	// Sweeps run one after another on the goroutine below, never
	// concurrently, so this needs no synchronization.
	var live bool

	sweep := metrics.Job("webhook_reconcile", func(ctx context.Context) error {
		hooks, err := bootstrap.ReconcileWebhooks(ctx, readClient, writeClient, conn, cfg, webhookURL)
		if err != nil {
			return fmt.Errorf("webhook reconciliation failed: %w", err)
		}

		err = checkWebhookReport(&hooks)
		if err != nil {
			return err
		}

		if !live {
			live = true

			metrics.SetWebhooksLive()
			zap.L().Info("live ingestion active",
				zap.Duration("uncovered_window", time.Since(liveFrom)),
				zap.Time("history_walked_until", liveFrom),
			)
		}

		return nil
	})
	onError := func(err error) {
		// scheduler.Every reports a run cut off by shutdown like any
		// other failure; that is not a sweep failing.
		if ctx.Err() != nil {
			return
		}

		if live {
			zap.L().Error("webhook reconciliation failed", zap.Error(err))

			return
		}

		logFirstSweepFailure(err)
	}

	jobs.Go(func() {
		zap.L().Info("registering event ingestion webhooks in the background")

		err := sweep(ctx)
		if err != nil {
			onError(err)
		}

		scheduler.Every(ctx, webhookReconcileInterval, sweep, onError)
	})
}

// logFirstSweepFailure logs a failed sweep while no sweep has succeeded
// since startup.
func logFirstSweepFailure(err error) {
	zap.L().Error("webhook reconciliation failed and no sweep has succeeded since startup, "+
		"so only hooks an earlier run registered (none on a first install) are delivering",
		zap.Duration("retry_in", webhookReconcileInterval),
		zap.Error(err),
	)
}

// checkWebhookReport logs a sweep's report, and fails a sweep that skipped
// every target it found.
func checkWebhookReport(hooks *bootstrap.WebhookReport) error {
	zap.L().Info("webhook reconciliation complete",
		zap.String("hook_scope", string(hooks.Scope)),
		zap.Int("hook_targets", hooks.Targets),
		zap.Int("hooks_created", hooks.Created),
		zap.Int("hooks_updated", hooks.Updated),
		zap.Int("hook_targets_skipped", hooks.Skipped),
	)

	if hooks.Targets == 0 && hooks.Skipped > 0 {
		return fmt.Errorf("webhook reconciliation registered no hook: all %d %s targets were skipped, "+
			"check --hook-scope and the write token's access", hooks.Skipped, hooks.Scope)
	}

	return nil
}

// startAchievementReconciliation periodically reconciles achievement
// definitions and delivers awards.
func startAchievementReconciliation(
	ctx context.Context,
	jobs *sync.WaitGroup,
	cfg *config.Config,
	conn *gorm.DB,
	writeClient *gitlabclient.WriteClient,
	namespaceID int64,
) {
	reconcile := metrics.Job("achievement_reconcile", func(ctx context.Context) error {
		hourly, err := bootstrap.RunHourlyReconciliation(ctx, writeClient, conn, namespaceID, cfg.AchievementsNamespace)
		if err != nil {
			return fmt.Errorf("achievement reconciliation failed: %w", err)
		}

		zap.L().Info("achievement reconciliation complete",
			zap.Int("achievements_recreated", hourly.Achievements.Recreated),
			zap.Int("achievements_adopted", hourly.Achievements.Adopted),
			zap.Int("achievements_updated", hourly.Achievements.Updated),
			zap.Int("achievements_unchanged", hourly.Achievements.Unchanged),
			zap.Int("exp_totals_corrected", hourly.ExpTotalsCorrected),
			zap.Int("awards_confirmed", hourly.Awards.Confirmed),
			zap.Int("awards_failed", hourly.Awards.Failed),
			zap.Int("awards_superseded", hourly.Awards.Superseded),
			zap.Int("awards_adopted", hourly.Awards.Adopted),
		)

		return nil
	})

	jobs.Go(func() {
		scheduler.Every(ctx, achievementReconcileInterval, reconcile, func(err error) {
			zap.L().Error("achievement reconciliation failed", zap.Error(err))
		})
	})
}
