//proof:target internal/db

package db

import (
	"math/rand/v2"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"
)

// leaseConn opens a migrated file-backed database, shared by every connection.
func leaseConn(t *testing.T) *gorm.DB {
	t.Helper()

	conn, err := Open("sqlite://" + filepath.Join(t.TempDir(), "lease.db"))
	if err != nil {
		t.Fatal(err)
	}

	err = Migrate(conn)
	if err != nil {
		t.Fatal(err)
	}

	return conn
}

// TestProofLeaseTakeover checks LEASE-1 and LEASE-5 on takeLease: over
// random claims, a lease is taken exactly when it is free or expired, a held
// claim is left as it was, concurrent takers of a free lease get it once, and
// a failing insert is reported only when no row holds the lease.
func TestProofLeaseTakeover(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(53, 54))
	conn := leaseConn(t)

	for run := range 200 {
		name := "lease" + strconv.Itoa(run)
		expired := random.IntN(3) == 0
		planted := random.IntN(4) > 0

		var before Lease

		if planted {
			offset := time.Duration(1+random.Int64N(3600)) * time.Second
			if expired {
				offset = -offset
			}

			before = Lease{Name: name, Owner: "holder", ExpiresAt: time.Now().UTC().Add(offset)}

			err := conn.Create(&before).Error
			if err != nil {
				t.Fatal(err)
			}
		}

		var taken atomic.Int32

		var wg sync.WaitGroup

		for taker := range 1 + random.IntN(4) {
			wg.Go(func() {
				got, err := takeLease(t.Context(), conn, name, "taker"+strconv.Itoa(taker), time.Minute)
				if err != nil {
					t.Error(err)
				}

				if got {
					taken.Add(1)
				}
			})
		}

		wg.Wait()

		var after Lease

		conn.Where("name = ?", name).First(&after)

		free := !planted || expired
		if free && taken.Load() != 1 || !free && taken.Load() != 0 {
			t.Fatalf("run %d: planted %v, expired %v: taken %d times", run, planted, expired, taken.Load())
		}

		if !free && (after.Owner != before.Owner || !after.ExpiresAt.Equal(before.ExpiresAt)) {
			t.Fatalf("run %d: a live claim became %+v", run, after)
		}
	}

	failing := leaseConn(t)

	err := failing.Create(&Lease{Name: "held", Owner: "holder", ExpiresAt: time.Now().UTC().Add(time.Hour)}).Error
	if err != nil {
		t.Fatal(err)
	}

	err = failing.Exec("CREATE TRIGGER refuse BEFORE INSERT ON leases BEGIN SELECT RAISE(ABORT, 'disk full'); END").Error
	if err != nil {
		t.Fatal(err)
	}

	if taken, err := takeLease(t.Context(), failing, "held", "taker", time.Minute); taken || err != nil {
		t.Fatalf("a held lease with failing inserts: taken %v, error %v", taken, err)
	}

	if taken, err := takeLease(t.Context(), failing, "absent", "taker", time.Minute); taken || err == nil {
		t.Fatalf("an absent lease with failing inserts: taken %v, error %v", taken, err)
	}
}

// leaseSchedulingMargin bounds how late a goroutine may observe a timer.
const leaseSchedulingMargin = 50 * time.Millisecond

// TestProofLeaseExclusive checks LEASE-2 and LEASE-3: a holder whose
// renewals hang, at once or after a random number of successes, has stopped
// within leaseSchedulingMargin of a contender taking its lease over.
func TestProofLeaseExclusive(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(55, 56))

	for run := range 12 {
		ttl := time.Duration(150+random.IntN(250)) * time.Millisecond

		hangAfter := time.Duration(random.Int64N(int64(2 * ttl)))
		if run%3 == 0 {
			hangAfter = 0
		}

		t.Run(strconv.Itoa(run), func(t *testing.T) {
			t.Parallel()

			conn := leaseConn(t)

			held, release, err := AcquireLease(t.Context(), conn, "exclusive", LeaseOptions{TTL: ttl, Retry: time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(release)

			time.Sleep(hangAfter)

			// The contender holds the database's write lock, so the holder's
			// renewals wait on it while the contender polls the lease.
			contender := conn.Begin()
			defer contender.Commit()

			err = contender.Create(&SyncState{Key: "lease-check", Value: "locked"}).Error
			if err != nil {
				t.Fatal(err)
			}

			for {
				taken, takeErr := takeLease(t.Context(), contender, "exclusive", "contender", time.Hour)
				if takeErr != nil {
					t.Fatal(takeErr)
				}

				if taken {
					break
				}

				time.Sleep(time.Millisecond)
			}

			select {
			case <-held.Done():
			case <-time.After(leaseSchedulingMargin):
				t.Fatalf("ttl %s, renewals hung after %s: the holder was still running when its lease was taken over", ttl, hangAfter)
			}
		})
	}
}
