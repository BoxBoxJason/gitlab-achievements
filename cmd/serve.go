package cmd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/bootstrap"
	"github.com/boxboxjason/gitlab-achievements/internal/config"
	"github.com/boxboxjason/gitlab-achievements/internal/engine"
	"github.com/boxboxjason/gitlab-achievements/internal/exclusion"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
	"github.com/boxboxjason/gitlab-achievements/internal/webhook"
)

// startMetricsServer serves Prometheus metrics on cfg.MetricsAddr and
// returns a function stopping it. The address is bound synchronously; later
// serve failures are logged.
func startMetricsServer(cfg *config.Config) (func(), error) {
	if !cfg.MetricsEnabled() {
		zap.L().Info("metrics disabled")

		return func() {}, nil
	}

	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", cfg.MetricsAddr)
	if err != nil {
		return nil, fmt.Errorf("failed to listen for metrics on %q: %w", cfg.MetricsAddr, err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /metrics", metrics.Handler())

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}

	go func() {
		zap.L().Info("serving metrics", zap.String("addr", listener.Addr().String()))

		serveErr := srv.Serve(listener)
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			zap.L().Error("metrics server stopped", zap.Error(serveErr))
		}
	}()

	return func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		shutdownErr := srv.Shutdown(shutdownCtx)
		if shutdownErr != nil {
			zap.L().Warn("failed to shut down metrics server gracefully", zap.Error(shutdownErr))
		}
	}, nil
}

// serve runs the HTTP server and the background jobs until ctx is
// cancelled, then shuts down. Background jobs are stopped and waited for
// before it returns.
func serve(ctx context.Context, deps *serverDeps, report *bootstrap.Report, webhookURL string, liveFrom time.Time) error {
	cfg, conn, readClient, writeClient := deps.cfg, deps.conn, deps.readClient, deps.writeClient

	ctx, cancelJobs := context.WithCancel(ctx)

	var jobs sync.WaitGroup

	defer stopJobs(cancelJobs, &jobs)

	queue, filter, err := startQueue(ctx, &jobs, cfg, conn, readClient)
	if err != nil {
		return err
	}

	httpSrv, err := buildServer(ctx, &jobs, deps, queue, filter)
	if err != nil {
		return err
	}

	serveErr := make(chan error, 1)

	go func() {
		zap.L().Info("listening", zap.String("addr", cfg.ListenAddr))

		listenErr := httpSrv.ListenAndServe()
		if listenErr != nil && !errors.Is(listenErr, http.ErrServerClosed) {
			serveErr <- listenErr

			return
		}

		serveErr <- nil
	}()

	startWebhookSync(ctx, &jobs, cfg, conn, readClient, writeClient, webhookURL, liveFrom)
	startAchievementReconciliation(ctx, &jobs, cfg, conn, writeClient, report.NamespaceID)
	startBackfill(ctx, &jobs, cfg, conn, writeClient, liveFrom)
	startReconcileLoop(ctx, &jobs, cfg, conn, writeClient)

	return awaitShutdown(ctx, serveErr, httpSrv, queue)
}

// awaitShutdown blocks until the listener fails or ctx is cancelled, then
// stops the listener if it is still up and drains the webhook queue.
func awaitShutdown(ctx context.Context, serveErr <-chan error, httpSrv *http.Server, queue *webhook.Queue) error {
	select {
	case err := <-serveErr:
		// The listener is already gone, so nothing further can arrive; what
		// it accepted before failing still deserves to be evaluated.
		drainQueue(queue) //nolint:contextcheck // drains on a fresh context, see drainQueue

		if err != nil {
			return fmt.Errorf("http server failed: %w", err)
		}
	case <-ctx.Done():
		zap.L().Info("shutting down")

		// ctx is already done: shut down on a fresh context.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		shutdownErr := httpSrv.Shutdown(shutdownCtx) //nolint:contextcheck // see comment above

		// Drain whatever the shutdown outcome.
		drainQueue(queue) //nolint:contextcheck // drains on a fresh context, see below

		if shutdownErr != nil {
			return fmt.Errorf("failed to shut down http server gracefully: %w", shutdownErr)
		}
	}

	return nil
}

// startQueue starts the webhook queue and its engine, and the bot sweep,
// and returns the exclusion filter.
func startQueue(
	ctx context.Context,
	jobs *sync.WaitGroup,
	cfg *config.Config,
	conn *gorm.DB,
	readClient *gitlabclient.ReadClient,
) (*webhook.Queue, *exclusion.Filter, error) {
	filter, err := applyExclusions(ctx, cfg, conn, readClient)
	if err != nil {
		return nil, nil, err
	}

	startBotSweep(ctx, jobs, cfg, conn)

	queue := webhook.NewQueue(engine.New(conn, engine.WithFilter(filter)), webhook.Options{})
	queue.Start(ctx)

	return queue, filter, nil
}

// stopJobs cancels the background jobs and waits up to jobShutdownTimeout
// for them to return.
func stopJobs(cancel context.CancelFunc, jobs *sync.WaitGroup) {
	cancel()

	stopped := make(chan struct{})

	go func() {
		jobs.Wait()
		close(stopped)
	}()

	timer := time.NewTimer(jobShutdownTimeout)
	defer timer.Stop()

	select {
	case <-stopped:
	case <-timer.C:
		zap.L().Warn("gave up waiting for background jobs to stop, any lease they hold expires on its own",
			zap.Duration("waited", jobShutdownTimeout),
		)
	}
}

// drainQueue waits up to webhookShutdownTimeout for queued activity to be
// evaluated, logging what is left.
func drainQueue(queue *webhook.Queue) {
	drainCtx, cancel := context.WithTimeout(context.Background(), webhookShutdownTimeout)
	defer cancel()

	err := queue.Shutdown(drainCtx)
	stats := queue.Stats()

	if err != nil {
		zap.L().Error("gave up draining accepted webhook activity, it was not evaluated",
			zap.Int("pending", stats.Pending),
			zap.Error(err),
		)

		return
	}

	zap.L().Info("webhook activity drained",
		zap.Int("pending", stats.Pending),
		zap.Int64("accepted", stats.Accepted),
		zap.Int64("processed", stats.Processed),
		zap.Int64("failed", stats.Failed),
		zap.Int64("rejected", stats.Rejected),
	)
}
