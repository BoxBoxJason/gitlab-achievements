package cmd

import (
	"context"
	"sync"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
	"github.com/boxboxjason/gitlab-achievements/internal/scheduler"
)

// startReconcileLoop runs the reconciliation sync in the background of the
// serving process, unless --reconcile=off: first after startupDelay, then
// every interval.
func startReconcileLoop(ctx context.Context, jobs *sync.WaitGroup, cfg *config.Config, conn *gorm.DB, writeClient *gitlabclient.WriteClient) {
	if config.ReconcileMode(cfg.ReconcileMode) == config.ReconcileModeOff {
		zap.L().Info("periodic reconciliation disabled, expecting an external `gitlab-achievements reconcile` schedule instead")

		return
	}

	delay := startupDelay(cfg.ReconcileInterval)

	zap.L().Info("periodic reconciliation scheduled",
		zap.Duration("interval", cfg.ReconcileInterval),
		zap.Duration("lookback", cfg.ReconcileLookback),
		zap.Duration("first_pass_in", delay),
	)

	pass := metrics.Job("activity_reconcile", func(ctx context.Context) error {
		return executeReconcile(ctx, cfg, conn, writeClient)
	})

	onError := func(err error) {
		zap.L().Error("activity reconciliation failed, the next pass covers the same window", zap.Error(err))
	}

	jobs.Go(func() {
		if !sleepOrDone(ctx, delay) {
			return
		}

		err := pass(ctx)
		if err != nil && ctx.Err() == nil {
			onError(err)
		}

		// scheduler.Every expects its caller to have done the initial run,
		// which is exactly what the pass above is.
		scheduler.Every(ctx, cfg.ReconcileInterval, pass, onError)
	})
}

// startupDelay is how long the first pass waits after the process starts,
// at most interval.
func startupDelay(interval time.Duration) time.Duration {
	return min(reconcileStartupDelay, interval)
}
