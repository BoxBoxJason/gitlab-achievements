// Package bootstrap configures the GitLab side of the app: Run verifies the
// tokens' access and reconciles the achievement catalog, and
// ReconcileWebhooks registers the event ingestion webhooks.
package bootstrap

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	"github.com/boxboxjason/gitlab-achievements/internal/config"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/engine"
)

// Client is everything bootstrap needs from the GitLab read and write
// clients, satisfied by *gitlabclient.ReadClient and *gitlabclient.WriteClient.
type Client struct {
	Read  readVerifier
	Write interface {
		writeVerifier
		achievementWriter
	}
}

// Report summarizes what a bootstrap run did.
type Report struct {
	Achievements AchievementsReport
	NamespaceID  int64
	// ExpTotalsCorrected counts users whose stored EXP total was corrected
	// after a definition's reward changed.
	ExpTotalsCorrected int
}

// Run verifies permissions and reconciles the achievement catalog. It does
// not register webhooks (see ReconcileWebhooks). Runs are serialized by
// db.BootstrapLease.
func Run(ctx context.Context, clients Client, conn *gorm.DB, cfg *config.Config) (*Report, error) {
	ctx, release, err := db.AcquireLease(ctx, conn, db.BootstrapLease, db.LeaseOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to acquire the bootstrap lease: %w", err)
	}

	defer release()

	namespaceID, err := verifyPermissions(ctx, clients.Read, clients.Write, cfg.AchievementsNamespace)
	if err != nil {
		return nil, fmt.Errorf("permission verification failed: %w", err)
	}

	achievements, err := ReconcileAchievements(ctx, clients.Write, conn, namespaceID, cfg.AchievementsNamespace, catalog.V1())
	if err != nil {
		return nil, fmt.Errorf("failed to sync achievement definitions: %w", err)
	}

	corrected, err := repairExpTotals(ctx, conn, achievements)
	if err != nil {
		return nil, err
	}

	return &Report{
		NamespaceID:        namespaceID,
		Achievements:       achievements,
		ExpTotalsCorrected: corrected,
	}, nil
}

// repairExpTotals recomputes every user's EXP total when the definition
// sync updated or recreated a definition.
func repairExpTotals(ctx context.Context, conn *gorm.DB, achievements AchievementsReport) (int, error) {
	if achievements.Updated == 0 && achievements.Recreated == 0 {
		return 0, nil
	}

	corrected, err := engine.RecomputeAll(ctx, conn)
	if err != nil {
		return 0, fmt.Errorf("failed to recompute EXP totals after a catalog change: %w", err)
	}

	return corrected, nil
}

// HourlyReport summarizes what RunHourlyReconciliation did.
type HourlyReport struct {
	Achievements AchievementsReport
	Awards       AwardsReport
	// ExpTotalsCorrected counts users whose stored EXP total was corrected
	// after a definition's reward changed.
	ExpTotalsCorrected int
}

// RunHourlyReconciliation reconciles the achievement definitions, under
// db.BootstrapLease, then delivers pending awards (see ReconcileAwards).
// namespaceID and namespaceFullPath identify the achievements namespace.
func RunHourlyReconciliation(ctx context.Context, write achievementWriter, conn *gorm.DB, namespaceID int64, namespaceFullPath string) (*HourlyReport, error) {
	achievements, corrected, err := reconcileDefinitions(ctx, write, conn, namespaceID, namespaceFullPath)
	if err != nil {
		return nil, err
	}

	awards, err := ReconcileAwards(ctx, write, conn)
	if err != nil {
		return nil, fmt.Errorf("failed to reconcile award status: %w", err)
	}

	return &HourlyReport{
		Achievements:       achievements,
		Awards:             awards,
		ExpTotalsCorrected: corrected,
	}, nil
}

// reconcileDefinitions is the definition half of RunHourlyReconciliation,
// run under the bootstrap lease.
func reconcileDefinitions(ctx context.Context, write achievementWriter, conn *gorm.DB, namespaceID int64, namespaceFullPath string) (AchievementsReport, int, error) {
	ctx, release, err := db.AcquireLease(ctx, conn, db.BootstrapLease, db.LeaseOptions{})
	if err != nil {
		return AchievementsReport{}, 0, fmt.Errorf("failed to acquire the bootstrap lease: %w", err)
	}

	defer release()

	achievements, err := ReconcileAchievements(ctx, write, conn, namespaceID, namespaceFullPath, catalog.V1())
	if err != nil {
		return AchievementsReport{}, 0, fmt.Errorf("failed to reconcile achievement definitions: %w", err)
	}

	corrected, err := repairExpTotals(ctx, conn, achievements)
	if err != nil {
		return AchievementsReport{}, 0, err
	}

	return achievements, corrected, nil
}
