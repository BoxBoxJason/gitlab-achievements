package db

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	// BootstrapLease names the lease the bootstrap sequence takes, and the
	// hourly re-check of the achievement definitions it creates.
	BootstrapLease = "bootstrap"

	// AwardsLease names the lease award delivery takes.
	AwardsLease = "awards"

	// WebhooksLease names the lease the webhook sweep takes.
	WebhooksLease = "webhooks"

	// DefaultLeaseTTL is how long a claim stands without renewal.
	DefaultLeaseTTL = 2 * time.Minute

	// DefaultLeaseRetry is how long a waiter sleeps between attempts.
	DefaultLeaseRetry = 5 * time.Second

	// renewalsPerTTL is how many renewals a holder attempts per TTL.
	renewalsPerTTL = 3

	// ownerBytes is the length of the random per-process owner ID. It only
	// has to be unique among the processes contending for one lease.
	ownerBytes = 16
)

// freedAt is the expiry written to a released lease: the Unix epoch.
func freedAt() time.Time {
	return time.Unix(0, 0).UTC()
}

// LeaseOptions tunes how long a claim stands and how often a waiter retries.
// The zero value is usable and means the defaults.
type LeaseOptions struct {
	// TTL is how long this process's claim stands without renewal.
	TTL time.Duration
	// Retry is how long a waiter sleeps between attempts.
	Retry time.Duration
}

func (o LeaseOptions) withDefaults() LeaseOptions {
	if o.TTL <= 0 {
		o.TTL = DefaultLeaseTTL
	}

	if o.Retry <= 0 {
		o.Retry = DefaultLeaseRetry
	}

	return o
}

// AcquireLease blocks until it holds the named lease, and returns a context
// that is cancelled once the lease is lost, no later than the claim expires.
// Work must run under the returned context.
//
// The returned release func gives the lease up and stops renewing it. It is
// safe to call more than once, and works after the caller's context ended.
// An error is only returned for a database failure or when ctx ends.
func AcquireLease(ctx context.Context, conn *gorm.DB, name string, opts LeaseOptions) (context.Context, func(), error) {
	opts = opts.withDefaults()

	owner, err := newOwnerID()
	if err != nil {
		return nil, nil, err
	}

	claimed, err := waitForLease(ctx, conn, name, owner, opts)
	if err != nil {
		return nil, nil, err
	}

	held, lost := context.WithCancel(ctx)
	stopped := make(chan struct{})

	go func() {
		defer close(stopped)

		renewLease(ctx, held, conn, name, owner, opts, claimed, lost)
	}()

	var once bool

	release := func() {
		if once {
			return
		}

		once = true

		lost()
		<-stopped

		releaseLease(ctx, conn, name, owner)
	}

	return held, release, nil
}

// waitForLease retries until the lease is this process's, the caller's
// context ends, or the database stops answering. It returns when the
// successful attempt started.
func waitForLease(ctx context.Context, conn *gorm.DB, name, owner string, opts LeaseOptions) (time.Time, error) {
	ticker := time.NewTicker(opts.Retry)
	defer ticker.Stop()

	var waited bool

	for {
		attempt := time.Now()

		taken, err := takeLease(ctx, conn, name, owner, opts.TTL)
		if err != nil {
			return time.Time{}, err
		}

		if taken {
			if waited {
				zap.L().Info("acquired the lease held by another process",
					zap.String("lease", name),
				)
			}

			return attempt, nil
		}

		if !waited {
			waited = true

			zap.L().Info("another process holds the lease, waiting for it",
				zap.String("lease", name),
				zap.Duration("retry_every", opts.Retry),
			)
		}

		select {
		case <-ctx.Done():
			return time.Time{}, fmt.Errorf("gave up waiting for the %q lease: %w", name, ctx.Err())
		case <-ticker.C:
		}
	}
}

// takeLease makes one attempt at the lease, reporting whether this process
// now holds it. It takes over an expired claim with a guarded UPDATE, or
// creates the row; the unique index on Name decides concurrent inserts.
//
// Proof: LEASE-1, LEASE-5 in _proofs/checks/db/lease/README.md.
func takeLease(ctx context.Context, conn *gorm.DB, name, owner string, ttl time.Duration) (bool, error) {
	now := time.Now().UTC()

	result := conn.WithContext(ctx).
		Model(&Lease{}).
		Where("name = ? AND expires_at < ?", name, now).
		Updates(map[string]any{"owner": owner, "expires_at": now.Add(ttl)})
	if result.Error != nil {
		return false, fmt.Errorf("failed to take the %q lease: %w", name, result.Error)
	}

	if result.RowsAffected > 0 {
		return true, nil
	}

	// No expired claim to take over: try to create the row, silently, as a
	// unique index collision only means another process holds it.
	insertErr := conn.WithContext(ctx).
		Session(&gorm.Session{Logger: logger.Discard}).
		Create(&Lease{
			Name:      name,
			Owner:     owner,
			ExpiresAt: now.Add(ttl),
		}).Error
	if insertErr == nil {
		return true, nil
	}

	// Rows are never deleted, so a collision leaves one behind.
	var rows int64

	err := conn.WithContext(ctx).Model(&Lease{}).Where("name = ?", name).Count(&rows).Error
	if err != nil || rows == 0 {
		return false, fmt.Errorf("failed to create the %q lease: %w", name, errors.Join(insertErr, err))
	}

	return false, nil
}

// renewLease renews the claim until ctx ends, and calls lost if another
// process takes it or no renewal succeeds within a TTL of the last one.
// claimed is when the attempt that took the lease started. Renewal runs under
// ctx, not held, which lost cancels.
//
// Proof: LEASE-3 in _proofs/checks/db/lease/README.md.
func renewLease(
	ctx, held context.Context,
	conn *gorm.DB,
	name, owner string,
	opts LeaseOptions,
	claimed time.Time,
	lost context.CancelFunc,
) {
	ticker := time.NewTicker(opts.TTL / renewalsPerTTL)
	defer ticker.Stop()

	// Fires when the claim runs out, even while a renewal is blocked.
	expiry := time.AfterFunc(time.Until(claimed.Add(opts.TTL)), func() {
		zap.L().Error("lost the lease: could not renew it before it ran out",
			zap.String("lease", name),
			zap.Duration("ttl", opts.TTL),
		)
		lost()
	})
	defer expiry.Stop()

	for {
		select {
		case <-held.Done():
			return
		case <-ticker.C:
		}

		attempt := time.Now()
		stillHeld, err := touchLease(ctx, conn, name, owner, opts.TTL)

		switch {
		case err != nil:
			zap.L().Warn("failed to renew the lease, will retry",
				zap.String("lease", name),
				zap.Error(err),
			)
		case !stillHeld:
			zap.L().Error("lost the lease: another process has taken it over",
				zap.String("lease", name),
			)
			lost()

			return
		default:
			expiry.Reset(time.Until(attempt.Add(opts.TTL)))
		}
	}
}

// touchLease extends this process's claim by ttl, reporting whether it still
// held the lease.
func touchLease(ctx context.Context, conn *gorm.DB, name, owner string, ttl time.Duration) (bool, error) {
	result := conn.WithContext(ctx).
		Model(&Lease{}).
		Where("name = ? AND owner = ?", name, owner).
		Update("expires_at", time.Now().UTC().Add(ttl))
	if result.Error != nil {
		return false, fmt.Errorf("failed to renew the %q lease: %w", name, result.Error)
	}

	return result.RowsAffected > 0, nil
}

// releaseLease frees the lease if this process still holds it. It runs
// detached from ctx's cancellation, and failures are only logged.
func releaseLease(ctx context.Context, conn *gorm.DB, name, owner string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), DefaultLeaseRetry)
	defer cancel()

	err := conn.WithContext(ctx).
		Model(&Lease{}).
		Where("name = ? AND owner = ?", name, owner).
		Update("expires_at", freedAt()).Error
	if err != nil {
		zap.L().Warn("failed to release the lease, it will expire on its own",
			zap.String("lease", name),
			zap.Error(err),
		)
	}
}

// newOwnerID mints the random identifier this process claims leases under.
func newOwnerID() (string, error) {
	buf := make([]byte, ownerBytes)

	_, err := rand.Read(buf)
	if err != nil {
		return "", fmt.Errorf("failed to generate a lease owner id: %w", err)
	}

	return hex.EncodeToString(buf), nil
}
