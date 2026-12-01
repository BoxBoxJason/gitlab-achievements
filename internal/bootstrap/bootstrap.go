// Package bootstrap self-configures everything this app needs on the
// GitLab side: on startup it verifies both tokens actually have the access
// they claim and idempotently creates/updates the achievement catalog, and
// ReconcileWebhooks registers the webhooks that feed event ingestion.
//
// Run is strictly required: any failure there (bad permissions, a rejected
// mutation) is returned to the caller, which is expected to fail the
// process rather than serve traffic in a half-working state. The webhook
// sweep is deliberately not part of it: it costs one request per group or
// project on the instance, which on a large Free-tier instance means
// minutes to hours, and nothing the server answers depends on it having
// finished. The server runs it in the background instead.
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
	// ExpTotalsCorrected counts users whose stored EXP total had to be
	// re-derived because the catalog changed what a tier they already hold
	// is worth. It is zero on any run that didn't retune the catalog.
	ExpTotalsCorrected int
}

// Run verifies permissions and idempotently reconciles the achievement
// catalog against the configured GitLab instance. It does not register
// webhooks: see ReconcileWebhooks, which the server runs in the background
// once it is already serving.
//
// Only one process bootstraps a given database at a time; a second waits
// its turn on a lease. The reconciliation decides what to create on GitLab
// by looking at this database, so two concurrent passes both read "not
// created yet" and both try to create it, which is exactly what a
// deployment running its historical walk as a separate Job hits on a first
// install. The lease is what keeps the two apart; achievement adoption (see
// ReconcileAchievements) is the second line of defence, since a pass that
// finds the achievements already on GitLab takes them over rather than
// failing on "Name has already been taken".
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

// repairExpTotals re-derives every user's EXP total when a definition sync
// changed one, and only then.
//
// A tier's EXP reward is stored on its definition, so retuning the catalog
// silently changes what tiers users already hold are worth. The engine
// keeps a total in step as awards land, but nothing about a retune awards
// anything, so without this a user who earns nothing new keeps the total
// the old catalog gave them indefinitely.
//
// Newly created definitions can't affect anyone: nobody holds an award for
// an achievement that didn't exist a moment ago. Adopted ones can't either,
// for the reverse reason: the achievement existed but this database had no
// row for it, so no award in here references it yet, and the awards GitLab
// holds against it are picked up by ReconcileAwards instead. Updated and
// recreated ones can, so those are what trigger the sweep.
//
// This also covers the upgrade that introduced EXP: every pre-existing
// definition row comes out of the migration worth nothing, so the first
// sync after it reports them all as updated and every user's total is built
// from scratch on that same startup.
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
	// ExpTotalsCorrected counts users whose stored EXP total had to be
	// re-derived because a reconciled definition changed what a tier they
	// already hold is worth.
	ExpTotalsCorrected int
}

// RunHourlyReconciliation re-checks achievement existence and retries any
// award GitLab hasn't yet confirmed. It is meant to be called on a
// recurring ~1h cadence (see ReconcileWebhooks for the equivalent webhook
// sweep), using the namespace ID resolved once by an earlier Run.
// namespaceFullPath must be the same namespace the ID was resolved from
// (cfg.AchievementsNamespace), since listing achievements is a GraphQL
// lookup keyed by full path rather than numeric ID.
//
// The definition half runs under the bootstrap lease, the same one Run
// takes, because it makes the same decisions: an hourly sweep overlapping a
// backfill Job's bootstrap would otherwise create the same achievement
// twice. The lease is given up before awards are delivered, which take
// their own (see ReconcileAwards), so a long delivery doesn't hold up a
// process waiting to bootstrap.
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
