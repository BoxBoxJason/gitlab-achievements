//proof:target internal/reconcile

package reconcile

import (
	"math/rand/v2"
	"net/http"
	"testing"
	"time"
)

// reconcileRandomTime returns an instant near startedAt in a random offset.
func reconcileRandomTime(random *rand.Rand) time.Time {
	offset := (random.IntN(27*4) - 12*4) * 15 * 60
	instant := startedAt.Add(time.Duration(random.Int64N(int64(30 * 24 * time.Hour))))

	return instant.In(time.FixedZone("", offset)).Truncate(time.Second)
}

// TestProofReconcileWindow checks REC-1 and REC-2 on window, and REC-5 and
// REC-6 on the after filter of walkProjectEvents, over random instants,
// look-backs, watermarks and time zones.
func TestProofReconcileWindow(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(29, 30))

	for run := range 300 {
		conn := testConn(t)
		now := reconcileRandomTime(random)
		lookback := time.Duration(1+random.IntN(72)) * time.Hour

		var watermark time.Time

		if run%4 > 0 {
			watermark = now.Add(-time.Duration(random.Int64N(int64(20 * 24 * time.Hour))))

			err := markCompleted(conn, watermark)
			if err != nil {
				t.Fatal(err)
			}
		}

		since, _, err := window(conn, now, lookback)
		if err != nil {
			t.Fatal(err)
		}

		if since.After(now.Add(-lookback)) {
			t.Fatalf("run %d: window opens at %s, after the look-back %s", run, since, now.Add(-lookback))
		}

		if !watermark.IsZero() && since.After(watermark.Add(-watermarkSlack)) {
			t.Fatalf("run %d: window opens at %s, after the watermark %s less the slack", run, since, watermark)
		}

		interval := time.Duration(random.Int64N(int64(lookback)))

		err = markCompleted(conn, now)
		if err != nil {
			t.Fatal(err)
		}

		next, _, err := window(conn, now.Add(interval), lookback)
		if err != nil {
			t.Fatal(err)
		}

		if !next.Before(now) {
			t.Fatalf("run %d: a pass %s later opens at %s, not before %s", run, interval, next, now)
		}

		read := oneProjectInstance()

		_, err = Run(t.Context(), read, testConn(t), &recorder{}, Options{Lookback: lookback, Now: func() time.Time { return now }})
		if err != nil {
			t.Fatal(err)
		}

		after := time.Time(*read.eventsOpt[1].After).Format(time.DateOnly)

		for range 20 {
			event := now.Add(-lookback).Add(time.Duration(random.Int64N(int64(lookback) + 1)))
			if event.UTC().Format(time.DateOnly) <= after {
				t.Fatalf("run %d: an event at %s is not after %s", run, event.UTC(), after)
			}
		}
	}
}

// TestProofReconcilePasses checks REC-3 and REC-4 over random sequences of
// passes in which project 1's pipelines are readable, unreadable, or fail
// the pass: the watermark only moves on success, and every pass reads them
// from no later than they were last read.
func TestProofReconcilePasses(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(31, 32))

	for run := range 40 {
		conn := testConn(t)
		read := oneProjectInstance()
		now := startedAt

		var lastRead time.Time

		for pass := range 30 {
			now = now.Add(time.Duration(30+random.IntN(180)) * time.Minute)
			read.pipelinesOpt = nil

			outcome := random.IntN(4)

			switch outcome {
			case 0:
				read.pipelinesErr = map[int64]error{1: statusErr(http.StatusForbidden)}
			case 1:
				read.pipelinesErr = map[int64]error{1: statusErr(http.StatusInternalServerError)}
			default:
				read.pipelinesErr = nil
			}

			before, _, err := CompletedAt(conn)
			if err != nil {
				t.Fatal(err)
			}

			_, runErr := Run(t.Context(), read, conn, &recorder{}, Options{Lookback: time.Hour, Now: func() time.Time { return now }})

			completed, _, err := CompletedAt(conn)
			if err != nil {
				t.Fatal(err)
			}

			if (runErr != nil) != (outcome == 1) {
				t.Fatalf("run %d, pass %d: outcome %d returned %v", run, pass, outcome, runErr)
			}

			if runErr != nil && !completed.Equal(before) {
				t.Fatalf("run %d, pass %d: a failed pass moved the watermark from %s to %s", run, pass, before, completed)
			}

			if runErr == nil && !completed.Equal(now) {
				t.Fatalf("run %d, pass %d: a successful pass left the watermark at %s", run, pass, completed)
			}

			from := read.pipelinesOpt[1].UpdatedAfter
			if !lastRead.IsZero() && from.After(lastRead) {
				t.Fatalf("run %d, pass %d: read pipelines from %s, last read at %s", run, pass, from, lastRead)
			}

			if outcome > 1 {
				lastRead = now
			}
		}
	}
}
