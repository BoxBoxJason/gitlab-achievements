// Package cmd wires the command-line interface for gitlab-achievements.
package cmd

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/bootstrap"
	"github.com/boxboxjason/gitlab-achievements/internal/config"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
	"github.com/boxboxjason/gitlab-achievements/internal/httpserver"
	"github.com/boxboxjason/gitlab-achievements/internal/logging"
	"github.com/boxboxjason/gitlab-achievements/internal/metrics"

	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

const (
	// shutdownTimeout bounds how long graceful shutdown waits for
	// in-flight requests to finish once a termination signal is received.
	shutdownTimeout = 10 * time.Second
	// readHeaderTimeout bounds how long the server waits to read request
	// headers, mitigating slow-loris style connections.
	readHeaderTimeout = 5 * time.Second
	// readTimeout bounds how long the server waits for a whole request,
	// body included.
	readTimeout = 30 * time.Second
	// writeTimeout bounds how long a response may take to write, measured
	// from the end of the request headers.
	writeTimeout = 30 * time.Second
	// idleTimeout bounds how long a keep-alive connection may sit unused
	// before the server closes it.
	idleTimeout = 2 * time.Minute
	// webhookReconcileInterval is how often the webhook sweep runs.
	webhookReconcileInterval = time.Hour
	// achievementReconcileInterval sets how often achievement existence and
	// award status are re-checked and repaired after bootstrap.
	achievementReconcileInterval = time.Hour
	// webhookShutdownTimeout bounds how long shutdown waits for activity
	// already accepted from GitLab to be evaluated before giving up on it.
	webhookShutdownTimeout = 15 * time.Second
	// jobShutdownTimeout bounds how long shutdown waits for the background
	// jobs to stop.
	jobShutdownTimeout = 10 * time.Second
	// readinessGitLabCheckTTL is how long a /readyz GitLab check result is
	// reused.
	readinessGitLabCheckTTL = 5 * time.Second
)

// version and buildTime may be set at build time with -ldflags. Unset,
// they are resolved from runtime/debug.ReadBuildInfo.
//
//nolint:gochecknoglobals // intentional ldflags injection targets
var (
	version   string // set via -X github.com/boxboxjason/gitlab-achievements/cmd.version=vX.Y.Z
	buildTime string // set via -X github.com/boxboxjason/gitlab-achievements/cmd.buildTime=2006-01-02T15:04:05Z
)

// Execute runs the CLI command.
func Execute() error {
	cfg := &config.Config{}

	err := buildRootCmd(cfg).Execute()
	if err != nil {
		return fmt.Errorf("gitlab-achievements: %w", err)
	}

	return nil
}

func buildRootCmd(cfg *config.Config) *cobra.Command {
	rootCmd := &cobra.Command{
		Use:     "gitlab-achievements",
		Version: versionInfo(),
		Short:   "Event-driven achievement awarder for self-hosted GitLab instances",
		Long:    "Watches a self-hosted GitLab instance's activity and automatically awards GitLab Achievements to users.",
		// Usage is not printed on errors, as flag defaults may hold secrets.
		SilenceUsage: true,
		// main prints the error Execute returns, for every subcommand;
		// letting cobra print it too only duplicates it.
		SilenceErrors: true,
		// Inherited by every subcommand, none of which defines its own.
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			return checkBoolEnv()
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			return run(cfg)
		},
	}

	bindFlags(rootCmd, cfg)
	rootCmd.AddCommand(buildBackfillCmd(cfg))
	rootCmd.AddCommand(buildReconcileCmd(cfg))
	rootCmd.AddCommand(buildUninstallCmd(cfg))

	return rootCmd
}

// logConfiguration logs the main settings, and warns about plain-http URLs.
func logConfiguration(cfg *config.Config) {
	zap.L().Info("configuration loaded",
		zap.String("gitlab_url", cfg.GitLabURL),
		zap.String("achievements_namespace", cfg.AchievementsNamespace),
		zap.String("listen_addr", cfg.ListenAddr),
	)

	for _, name := range cfg.InsecureURLs() {
		zap.L().Warn("a URL setting uses plain http: the credentials sent to or from it cross the network unencrypted",
			zap.String("setting", name),
		)
	}
}

// run runs the server.
func run(cfg *config.Config) error {
	err := cfg.Validate()
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	logger, err := logging.Setup(cfg.LogLevel)
	if err != nil {
		return fmt.Errorf("failed to set up logger: %w", err)
	}

	defer logger.Sync() //nolint:errcheck // ignore sync errors on exit

	logConfiguration(cfg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	metrics.SetBuildInfo(resolveVersion())

	// Started before bootstrap, so a slow start is observable.
	stopMetrics, err := startMetricsServer(cfg)
	if err != nil {
		return err
	}

	defer stopMetrics()

	database, err := openDatabase(cfg)
	if err != nil {
		return err
	}

	defer database.close()

	zap.L().Info("database connected and migrated")

	webhookURL := cfg.WebhookURL + httpserver.WebhookPath

	// liveFrom is captured before the webhook sweep registers hooks, and is
	// the backfill's ceiling (see backfill.Options.Until).
	liveFrom := time.Now()

	app, err := bootstrapApp(ctx, cfg, database.conn)
	if err != nil {
		return err
	}

	deps := &serverDeps{
		cfg:         cfg,
		conn:        database.conn,
		sqlDB:       database.sql,
		readClient:  app.read,
		writeClient: app.write,
	}

	return serve(ctx, deps, app.report, webhookURL, liveFrom)
}

// openDatabase connects to the database, verifies the connection, and
// brings the schema up to date.
func openDatabase(cfg *config.Config) (*database, error) {
	conn, err := db.Open(cfg.DatabaseDSN)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	sqlDB, err := conn.DB()
	if err != nil {
		return nil, fmt.Errorf("failed to access underlying database connection: %w", err)
	}

	err = db.Migrate(conn)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("failed to migrate database schema: %w", err), sqlDB.Close())
	}

	return &database{conn: conn, sql: sqlDB}, nil
}

// database is an open, migrated database connection.
type database struct {
	conn *gorm.DB
	sql  *sql.DB
}

// close closes the connection, logging a failure.
func (d *database) close() {
	err := d.sql.Close()
	if err != nil {
		zap.L().Warn("failed to close the database connection", zap.Error(err))
	}
}

// bootstrapped holds the GitLab clients and the bootstrap report.
type bootstrapped struct {
	read   *gitlabclient.ReadClient
	write  *gitlabclient.WriteClient
	report *bootstrap.Report
}

// serverDeps are the dependencies the serving process shares.
type serverDeps struct {
	cfg         *config.Config
	conn        *gorm.DB
	sqlDB       *sql.DB
	readClient  *gitlabclient.ReadClient
	writeClient *gitlabclient.WriteClient
}

// bootstrapApp builds the GitLab clients and runs bootstrap.
func bootstrapApp(ctx context.Context, cfg *config.Config, conn *gorm.DB) (*bootstrapped, error) {
	readClient, err := gitlabclient.NewReadClient(cfg.GitLabURL, cfg.GitLabReadToken)
	if err != nil {
		return nil, fmt.Errorf("failed to build gitlab read client: %w", err)
	}

	writeClient, err := gitlabclient.NewWriteClient(cfg.GitLabURL, cfg.GitLabWriteToken)
	if err != nil {
		return nil, fmt.Errorf("failed to build gitlab write client: %w", err)
	}

	report, err := bootstrap.Run(ctx, bootstrap.Client{Read: readClient, Write: writeClient}, conn, cfg)
	if err != nil {
		return nil, fmt.Errorf("bootstrap failed: %w", err)
	}

	zap.L().Info("bootstrap complete",
		zap.Int64("namespace_id", report.NamespaceID),
		zap.Int("achievements_created", report.Achievements.Created),
		zap.Int("achievements_adopted", report.Achievements.Adopted),
		zap.Int("achievements_updated", report.Achievements.Updated),
		zap.Int("achievements_recreated", report.Achievements.Recreated),
		zap.Int("achievements_unchanged", report.Achievements.Unchanged),
		zap.Int("exp_totals_corrected", report.ExpTotalsCorrected),
	)

	return &bootstrapped{read: readClient, write: writeClient, report: report}, nil
}
