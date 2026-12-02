package cmd

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// run closes the database as soon as serve returns, so a job still running
// then is cut off before it can release its lease. stopJobs has to cancel
// the jobs and wait for them to return, lease release included.
func TestStopJobs_CancelsAndWaitsForTheJobs(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())

	var (
		jobs     sync.WaitGroup
		released atomic.Bool
	)

	jobs.Go(func() {
		<-ctx.Done()

		// Stands in for a lease release, which runs after the job's
		// context is gone and takes a moment of its own.
		time.Sleep(50 * time.Millisecond)
		released.Store(true)
	})

	stopJobs(cancel, &jobs)

	if !released.Load() {
		t.Error("expected stopJobs to return only after the job finished cleaning up")
	}
}
