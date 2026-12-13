package db_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// openMigratedTestDB opens a migrated file-backed SQLite database, so every
// connection in the pool shares it.
func openMigratedTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	conn, err := db.Open("sqlite://" + filepath.Join(t.TempDir(), "leases.db"))
	if err != nil {
		t.Fatalf("failed to open the test database: %v", err)
	}

	err = db.Migrate(conn)
	if err != nil {
		t.Fatalf("failed to migrate the test database: %v", err)
	}

	return conn
}

func TestAcquireLease_HeldContextStaysLiveUntilReleased(t *testing.T) {
	t.Parallel()

	conn := openMigratedTestDB(t)

	held, release, err := db.AcquireLease(t.Context(), conn, db.BootstrapLease, db.LeaseOptions{})
	if err != nil {
		t.Fatalf("expected to take an uncontended lease, got: %v", err)
	}

	if held.Err() != nil {
		t.Fatalf("expected the held context to be live, got: %v", held.Err())
	}

	release()

	if held.Err() == nil {
		t.Error("expected releasing the lease to cancel the held context")
	}
}

func TestAcquireLease_ReleaseIsRepeatable(t *testing.T) {
	t.Parallel()

	conn := openMigratedTestDB(t)

	_, release, err := db.AcquireLease(t.Context(), conn, db.BootstrapLease, db.LeaseOptions{})
	if err != nil {
		t.Fatalf("expected to take an uncontended lease, got: %v", err)
	}

	release()
	release()
}

// TestAcquireLease_SecondCallerWaits is the property the bootstrap race
// needs: while one process holds the lease, another does not get it.
func TestAcquireLease_SecondCallerWaits(t *testing.T) {
	t.Parallel()

	conn := openMigratedTestDB(t)

	_, release, err := db.AcquireLease(t.Context(), conn, db.BootstrapLease, db.LeaseOptions{})
	if err != nil {
		t.Fatalf("expected to take an uncontended lease, got: %v", err)
	}

	t.Cleanup(release)

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	t.Cleanup(cancel)

	_, _, err = db.AcquireLease(ctx, conn, db.BootstrapLease, db.LeaseOptions{Retry: 10 * time.Millisecond})
	if err == nil {
		t.Fatal("expected the second caller to be kept waiting while the lease is held")
	}
}

// TestAcquireLease_HandedOverOnRelease checks the waiter is not merely
// blocked but actually gets the lease once the holder gives it up.
func TestAcquireLease_HandedOverOnRelease(t *testing.T) {
	t.Parallel()

	conn := openMigratedTestDB(t)

	_, release, err := db.AcquireLease(t.Context(), conn, db.BootstrapLease, db.LeaseOptions{})
	if err != nil {
		t.Fatalf("expected to take an uncontended lease, got: %v", err)
	}

	taken := make(chan error, 1)

	go func() {
		_, secondRelease, secondErr := db.AcquireLease(t.Context(), conn, db.BootstrapLease, db.LeaseOptions{
			Retry: 10 * time.Millisecond,
		})
		if secondErr == nil {
			secondRelease()
		}

		taken <- secondErr
	}()

	release()

	select {
	case secondErr := <-taken:
		if secondErr != nil {
			t.Fatalf("expected the waiter to take the released lease, got: %v", secondErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("expected the waiter to take the lease once it was released")
	}
}

// TestAcquireLease_ExpiredClaimIsTakenOver checks that an expired claim is
// taken over. The dead holder is written directly.
func TestAcquireLease_ExpiredClaimIsTakenOver(t *testing.T) {
	t.Parallel()

	conn := openMigratedTestDB(t)

	err := conn.Create(&db.Lease{
		Name:      db.BootstrapLease,
		Owner:     "a-process-that-died",
		ExpiresAt: time.Now().UTC().Add(-time.Minute),
	}).Error
	if err != nil {
		t.Fatalf("failed to plant an expired lease: %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)

	_, release, err := db.AcquireLease(ctx, conn, db.BootstrapLease, db.LeaseOptions{Retry: 10 * time.Millisecond})
	if err != nil {
		t.Fatalf("expected an expired claim to be taken over, got: %v", err)
	}

	release()
}

// TestAcquireLease_LiveHolderIsNotExpiredOutFromUnderItself checks that a
// holder outliving one TTL keeps its claim.
func TestAcquireLease_LiveHolderIsNotExpiredOutFromUnderItself(t *testing.T) {
	t.Parallel()

	conn := openMigratedTestDB(t)

	held, release, err := db.AcquireLease(t.Context(), conn, db.BootstrapLease, db.LeaseOptions{
		TTL:   300 * time.Millisecond,
		Retry: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("expected to take an uncontended lease, got: %v", err)
	}

	t.Cleanup(release)

	time.Sleep(time.Second)

	if held.Err() != nil {
		t.Fatalf("expected the holder to keep its lease while working, got: %v", held.Err())
	}

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	t.Cleanup(cancel)

	_, _, err = db.AcquireLease(ctx, conn, db.BootstrapLease, db.LeaseOptions{Retry: 10 * time.Millisecond})
	if err == nil {
		t.Error("expected a waiter to be kept out by the renewed claim")
	}
}

// TestAcquireLease_TakeoverCancelsTheOriginalHolder checks that a holder
// whose claim was taken over has its context cancelled.
func TestAcquireLease_TakeoverCancelsTheOriginalHolder(t *testing.T) {
	t.Parallel()

	conn := openMigratedTestDB(t)

	held, release, err := db.AcquireLease(t.Context(), conn, db.BootstrapLease, db.LeaseOptions{
		TTL:   60 * time.Millisecond,
		Retry: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("expected to take an uncontended lease, got: %v", err)
	}

	t.Cleanup(release)

	// Another process takes the row over directly, which is what it would
	// do once this holder's claim ran out.
	err = conn.Model(&db.Lease{}).
		Where("name = ?", db.BootstrapLease).
		Updates(map[string]any{
			"owner":      "somebody-else",
			"expires_at": time.Now().UTC().Add(time.Hour),
		}).Error
	if err != nil {
		t.Fatalf("failed to simulate a takeover: %v", err)
	}

	select {
	case <-held.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("expected the displaced holder's context to be cancelled")
	}
}

func TestAcquireLease_SeparateNamesDoNotContend(t *testing.T) {
	t.Parallel()

	conn := openMigratedTestDB(t)

	_, release, err := db.AcquireLease(t.Context(), conn, db.BootstrapLease, db.LeaseOptions{})
	if err != nil {
		t.Fatalf("expected to take an uncontended lease, got: %v", err)
	}

	t.Cleanup(release)

	_, otherRelease, err := db.AcquireLease(t.Context(), conn, "something-else", db.LeaseOptions{
		Retry: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("expected an unrelated lease to be free, got: %v", err)
	}

	otherRelease()
}

func TestAcquireLease_HolderStopsByTheTimeItsClaimExpires(t *testing.T) {
	t.Parallel()

	conn := openMigratedTestDB(t)

	held, release, err := db.AcquireLease(t.Context(), conn, "expiring", db.LeaseOptions{TTL: 600 * time.Millisecond})
	if err != nil {
		t.Fatalf("expected to take an uncontended lease, got: %v", err)
	}

	t.Cleanup(release)

	// Every renewal fails from here on.
	err = conn.Exec("CREATE TRIGGER refuse BEFORE UPDATE ON leases BEGIN SELECT RAISE(ABORT, 'unreachable'); END").Error
	if err != nil {
		t.Fatalf("failed to block renewals: %v", err)
	}

	var lease db.Lease

	err = conn.Where("name = ?", "expiring").First(&lease).Error
	if err != nil {
		t.Fatalf("failed to read the claim: %v", err)
	}

	<-held.Done()

	// The margin absorbs scheduling delay, and is under a renewal interval.
	if late := time.Since(lease.ExpiresAt); late > 100*time.Millisecond {
		t.Errorf("expected the holder to stop by expiry, was %s late", late)
	}
}

func TestAcquireLease_ReportsAFailingInsert(t *testing.T) {
	t.Parallel()

	conn := openMigratedTestDB(t)

	err := conn.Exec("CREATE TRIGGER refuse BEFORE INSERT ON leases BEGIN SELECT RAISE(ABORT, 'disk full'); END").Error
	if err != nil {
		t.Fatalf("failed to block inserts: %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)

	_, _, err = db.AcquireLease(ctx, conn, "failing", db.LeaseOptions{Retry: 10 * time.Millisecond})
	if err == nil || ctx.Err() != nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("expected the insert failure, got: %v", err)
	}
}
