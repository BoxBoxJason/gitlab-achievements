package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/backfill"
	"github.com/boxboxjason/gitlab-achievements/internal/bootstrap"
	"github.com/boxboxjason/gitlab-achievements/internal/config"
	"github.com/boxboxjason/gitlab-achievements/internal/engine"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
	"github.com/boxboxjason/gitlab-achievements/internal/logging"
	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
)

// readRequestBurst is the rate limiter burst of instance-wide read sweeps
// (backfill and reconciliation).
const readRequestBurst = 1

// buildBackfillCmd builds the subcommand that walks the instance's history
// once and exits.
func buildBackfillCmd(cfg *config.Config) *cobra.Command {
	return &cobra.Command{
		Use:   "backfill",
		Short: "Walk the instance's history once, awarding achievements for past activity",
		Long: "Walks every project the read token can see and replays its history through the achievement engine, " +
			"so activity that happened before this app existed still earns achievements.\n\n" +
			"Bootstrap runs first, exactly as it does when serving: the walk needs the achievement definitions it " +
			"creates, and running it here keeps a one-off backfill job from depending on a serving instance having " +
			"started first.\n\n" +
			"The walk resumes from wherever a previous run stopped, and does nothing at all if history has already " +
			"been walked end to end. Pass --backfill=force to walk it again anyway.",
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runBackfill(cfg)
		},
	}
}

// runBackfill is the `backfill` subcommand's entry point: the server's
// startup sequence, then the walk. It runs regardless of --backfill=off;
// --backfill=force bypasses the completion watermark.
func runBackfill(cfg *config.Config) error {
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

	app, err := bootstrapApp(ctx, cfg, conn)
	if err != nil {
		return err
	}

	writeClient := app.write

	// See runReconcile: the awards this run delivers must not reach a user
	// listed since the server last started.
	_, err = applyExclusions(ctx, cfg, conn, nil)
	if err != nil {
		return err
	}

	// A one-off walk has no ceiling.
	return executeBackfill(ctx, cfg, conn, writeClient, time.Time{}, forceBackfill(cfg))
}

// startBackfill runs the historical walk in the background of the serving
// process, unless --backfill=off. Failures are logged; the next start
// resumes the walk.
func startBackfill(
	ctx context.Context,
	jobs *sync.WaitGroup,
	cfg *config.Config,
	conn *gorm.DB,
	writeClient *gitlabclient.WriteClient,
	liveFrom time.Time,
) {
	if config.BackfillMode(cfg.BackfillMode) == config.BackfillModeOff {
		zap.L().Info("historical backfill disabled, expecting an explicit `gitlab-achievements backfill` run instead")

		return
	}

	jobs.Go(func() {
		err := metrics.Job("backfill", func(ctx context.Context) error {
			return executeBackfill(ctx, cfg, conn, writeClient, liveFrom, forceBackfill(cfg))
		})(ctx)
		if err != nil && ctx.Err() == nil {
			zap.L().Error("historical backfill failed, its progress is saved and it resumes on the next start", zap.Error(err))
		}
	})
}

// executeBackfill walks the instance's history through the engine, with a
// rate-limited read client of its own, then delivers the resulting awards.
func executeBackfill(
	ctx context.Context,
	cfg *config.Config,
	conn *gorm.DB,
	writeClient *gitlabclient.WriteClient,
	until time.Time,
	force bool,
) error {
	since, err := cfg.ParseBackfillSince()
	if err != nil {
		return fmt.Errorf("invalid backfill window: %w", err)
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

	zap.L().Info("historical backfill starting",
		zap.Float64("requests_per_second", cfg.BackfillRate),
		zap.Int("concurrency", cfg.BackfillConcurrency),
		zap.Bool("force", force),
		zap.String("since", backfillSinceField(since)),
	)

	report, err := backfill.Run(ctx, readClient, conn, achievements, &backfill.Options{
		Since:       since,
		Until:       until,
		Force:       force,
		Concurrency: cfg.BackfillConcurrency,
		Commits:     eventsapi.NewCounter(writeClient, readClient, eventsapi.WithCommitGraph(readClient)),
		Actors:      achievements,
	})
	if err != nil {
		return fmt.Errorf("historical backfill failed: %w", err)
	}

	if report.AlreadyComplete {
		zap.L().Info("historical backfill already complete, nothing to do",
			zap.Time("completed_at", report.CompletedAt),
		)

		return nil
	}

	logBackfillReport(report, achievements.Stats())

	return deliverPendingAwards(ctx, writeClient, conn, "backfill")
}

// logBackfillReport records what the walk covered and what it earned, in
// one place so the walk's own function stays about running it.
func logBackfillReport(report *backfill.Report, stats engine.Stats) {
	zap.L().Info("historical backfill complete",
		zap.Bool("resumed", report.Resumed),
		zap.Int("projects", report.Projects),
		zap.Int("projects_skipped", report.ProjectsSkipped),
		zap.Int("events", report.Events),
		zap.Int("pipelines", report.Pipelines),
		zap.Int("merge_requests", report.MergeRequests),
		zap.Int("releases", report.Releases),
		zap.Int64("activity_counted", stats.Processed),
		zap.Int64("activity_skipped", stats.Skipped),
		zap.Int64("achievements_earned", stats.Awarded),
	)
}

// deliverPendingAwards delivers the awards a read sweep recorded to GitLab.
// source names the sweep in the log.
func deliverPendingAwards(ctx context.Context, writeClient *gitlabclient.WriteClient, conn *gorm.DB, source string) error {
	awards, err := bootstrap.ReconcileAwards(ctx, writeClient, conn)
	if err != nil {
		return fmt.Errorf("failed to deliver awards earned by %s: %w", source, err)
	}

	zap.L().Info("awards delivered",
		zap.String("source", source),
		zap.Int("awards_confirmed", awards.Confirmed),
		zap.Int("awards_failed", awards.Failed),
		zap.Int("awards_superseded", awards.Superseded),
		zap.Int("awards_adopted", awards.Adopted),
	)

	return nil
}

// forceBackfill reports whether the configured mode says to walk history
// again even though it was already walked.
func forceBackfill(cfg *config.Config) bool {
	return config.BackfillMode(cfg.BackfillMode) == config.BackfillModeForce
}

// backfillSinceField renders the resolved look-back floor for logging,
// naming the unbounded case rather than logging a zero timestamp.
func backfillSinceField(since time.Time) string {
	if since.IsZero() {
		return "full history"
	}

	return since.Format(time.RFC3339)
}
