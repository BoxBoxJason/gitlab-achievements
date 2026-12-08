package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/backfill"
	"github.com/boxboxjason/gitlab-achievements/internal/config"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/engine"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
	"github.com/boxboxjason/gitlab-achievements/internal/logging"
	"github.com/boxboxjason/gitlab-achievements/internal/reconcile"
)

// reconcileStartupDelay is how long the in-process sync waits before its
// first pass; see startupDelay.
const reconcileStartupDelay = 5 * time.Minute

// errNotBootstrapped reports that the database holds no achievement
// definitions.
var errNotBootstrapped = errors.New("no achievement definitions in the database: " +
	"start the server or run `gitlab-achievements backfill` once before reconciling")

// buildReconcileCmd builds the subcommand that runs one reconciliation pass
// and exits.
func buildReconcileCmd(cfg *config.Config) *cobra.Command {
	return &cobra.Command{
		Use:   "reconcile",
		Short: "Re-read recent instance activity once, healing anything the webhooks dropped",
		Long: "Re-reads the last --reconcile-lookback of instance activity through the Events API and replays it " +
			"through the achievement engine, so activity whose webhook delivery was lost (GitLab downtime, a " +
			"network blip, a deploy) still earns achievements.\n\n" +
			"Activity that was already counted is discarded rather than counted again: both paths derive the same " +
			"dedup key for the same activity, so a pass over a window the webhooks covered correctly is a no-op.\n\n" +
			"Unlike the server and the `backfill` subcommand this does not bootstrap: it reads GitLab and writes " +
			"awards, but creates no achievements. Like every subcommand it registers no webhooks either, since only " +
			"the server's background sweep does, so running it on a schedule costs one sweep of recently active " +
			"projects and nothing more.\n\n" +
			"The window widens on its own to cover everything since the last successful pass, so a run that was " +
			"missed or that failed is made up by the next one rather than leaving a hole.",
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runReconcile(cfg)
		},
	}
}

// runReconcile is the `reconcile` subcommand's entry point. It runs
// regardless of --reconcile=off.
func runReconcile(cfg *config.Config) error {
	err := cfg.Validate()
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	logger, err := logging.Setup(cfg.LogLevel)
	if err != nil {
		return fmt.Errorf("failed to set up logger: %w", err)
	}

	defer logger.Sync() //nolint:errcheck // ignore sync errors on exit

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := openDatabase(cfg)
	if err != nil {
		return err
	}

	defer database.close()

	conn := database.conn

	err = requireBootstrapped(conn)
	if err != nil {
		return err
	}

	writeClient, err := gitlabclient.NewWriteClient(cfg.GitLabURL, cfg.GitLabWriteToken)
	if err != nil {
		return fmt.Errorf("failed to build gitlab write client: %w", err)
	}

	// Apply the current exclusion settings before delivering awards.
	_, err = applyExclusions(ctx, cfg, conn, nil)
	if err != nil {
		return err
	}

	return executeReconcile(ctx, cfg, conn, writeClient)
}

// sleepOrDone waits for d, reporting false if ctx was cancelled first.
func sleepOrDone(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// executeReconcile runs one pass, with a rate-limited read client of its
// own, and delivers the resulting awards.
func executeReconcile(ctx context.Context, cfg *config.Config, conn *gorm.DB, writeClient *gitlabclient.WriteClient) error {
	ready, err := historyWalked(conn)
	if err != nil {
		return err
	}

	// Reconciliation waits for the backfill to complete.
	if !ready {
		zap.L().Info("skipping activity reconciliation until the historical backfill has completed")

		return nil
	}

	readClient, err := gitlabclient.NewReadClient(
		cfg.GitLabURL,
		cfg.GitLabReadToken,
		gitlabclient.WithRateLimit(cfg.BackfillRate, readRequestBurst),
	)
	if err != nil {
		return fmt.Errorf("failed to build rate-limited gitlab read client: %w", err)
	}

	filter, err := buildExclusionFilter(cfg, conn, readClient)
	if err != nil {
		return err
	}

	achievements := engine.New(conn, engine.WithFilter(filter))

	report, err := reconcile.Run(ctx, readClient, conn, achievements, reconcile.Options{
		Lookback: cfg.ReconcileLookback,
		Commits:  eventsapi.NewCounter(writeClient, readClient),
		Actors:   achievements,
	})
	if err != nil {
		return fmt.Errorf("activity reconciliation failed: %w", err)
	}

	logReconcileReport(report, achievements.Stats())

	return deliverPendingAwards(ctx, writeClient, conn, "reconciliation")
}

// logReconcileReport logs what a pass covered and recovered.
// activity_counted is the activity webhooks had missed.
func logReconcileReport(report *reconcile.Report, stats engine.Stats) {
	fields := []zap.Field{
		zap.Time("since", report.Since),
		zap.Time("until", report.Until),
		zap.Int("projects", report.Projects),
		zap.Int("projects_skipped", report.ProjectsSkipped),
		zap.Int("events", report.Events),
		zap.Int("pipelines", report.Pipelines),
		zap.Int("merge_requests", report.MergeRequests),
		zap.Int("releases", report.Releases),
		zap.Int64("activity_counted", stats.Processed),
		zap.Int64("activity_skipped", stats.Skipped),
		zap.Int64("achievements_earned", stats.Awarded),
	}

	if report.Gap > 0 {
		zap.L().Warn("activity reconciliation complete, having made up for missed passes",
			append(fields, zap.Duration("gap", report.Gap))...)

		return
	}

	zap.L().Info("activity reconciliation complete", fields...)
}

// historyWalked reports whether the instance's history has been walked end
// to end, which is what the reconciliation sync waits for.
func historyWalked(conn *gorm.DB) (bool, error) {
	_, done, err := backfill.CompletedAt(conn)
	if err != nil {
		return false, fmt.Errorf("failed to read the backfill completion watermark: %w", err)
	}

	return done, nil
}

// requireBootstrapped fails when the database has no achievement
// definitions.
func requireBootstrapped(conn *gorm.DB) error {
	var definitions int64

	err := conn.Model(&db.AchievementDefinition{}).Count(&definitions).Error
	if err != nil {
		return fmt.Errorf("failed to count achievement definitions: %w", err)
	}

	if definitions == 0 {
		return errNotBootstrapped
	}

	return nil
}
