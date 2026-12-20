package webhook

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
)

const (
	// DefaultQueueSize is how many activities may wait to be evaluated.
	DefaultQueueSize = 2048
	// DefaultWorkers is how many activities are evaluated concurrently.
	DefaultWorkers = 4
	// DefaultMaxAttempts is how many times an activity is evaluated before
	// it is dropped.
	DefaultMaxAttempts = 4
	// DefaultRetryBackoff is the delay before the second attempt; it doubles
	// with each further one.
	DefaultRetryBackoff = 250 * time.Millisecond
	// enqueueTimeout bounds how long a delivery waits for queue space.
	enqueueTimeout = 5 * time.Second
)

// ErrQueueFull reports that a delivery could not be queued in time.
var ErrQueueFull = errors.New("activity queue is full")

// ErrShuttingDown reports that a delivery arrived after Shutdown.
var ErrShuttingDown = errors.New("activity queue is shutting down")

// Options tunes a Queue. Zero values select the defaults.
type Options struct {
	// Size is the queue's capacity in activities.
	Size int
	// Workers is how many activities are evaluated concurrently.
	Workers int
	// MaxAttempts is how many times one activity is tried.
	MaxAttempts int
	// RetryBackoff is the delay before the second attempt, doubling after.
	RetryBackoff time.Duration
}

// Queue evaluates normalized activities in background workers, so
// deliveries are answered before evaluation. Failed evaluations are retried,
// then logged with their dedup key.
type Queue struct {
	processor activity.Processor
	events    chan activity.Event
	// done is closed by Shutdown to stop accepting work, and sealed once no
	// Enqueue can send any more. events is never closed.
	done   chan struct{}
	sealed chan struct{}
	// stopWork cancels the workers' context. It is set by Start.
	stopWork context.CancelFunc
	// intake is held shared while an activity is being sent.
	intake    sync.RWMutex
	opts      Options
	wg        sync.WaitGroup
	accepted  atomic.Int64
	processed atomic.Int64
	failed    atomic.Int64
	rejected  atomic.Int64
	closeOnce sync.Once
}

// QueueStats summarizes what a Queue has handled since it was built.
type QueueStats struct {
	// Accepted counts activities taken onto the queue.
	Accepted int64
	// Processed counts activities the engine evaluated successfully.
	Processed int64
	// Failed counts activities dropped after exhausting their attempts.
	Failed int64
	// Rejected counts activities refused because the queue was full.
	Rejected int64
	// Pending counts activities waiting to be evaluated right now.
	Pending int
}

// NewQueue builds a Queue feeding processor. Call Start to begin draining
// it.
func NewQueue(processor activity.Processor, opts Options) *Queue {
	opts.applyDefaults()

	queue := &Queue{
		processor: processor,
		events:    make(chan activity.Event, opts.Size),
		done:      make(chan struct{}),
		sealed:    make(chan struct{}),
		opts:      opts,
	}

	metrics.TrackQueue(func() int { return len(queue.events) }, opts.Size)

	return queue
}

// applyDefaults replaces zero values with the defaults.
func (o *Options) applyDefaults() {
	if o.Size <= 0 {
		o.Size = DefaultQueueSize
	}

	if o.Workers <= 0 {
		o.Workers = DefaultWorkers
	}

	if o.MaxAttempts <= 0 {
		o.MaxAttempts = DefaultMaxAttempts
	}

	if o.RetryBackoff <= 0 {
		o.RetryBackoff = DefaultRetryBackoff
	}
}

// Start launches the workers. ctx provides values but not cancellation:
// only Shutdown stops the workers, after draining the queue.
func (q *Queue) Start(ctx context.Context) {
	workCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
	q.stopWork = stop

	for range q.opts.Workers {
		q.wg.Go(func() {
			q.work(workCtx)
		})
	}
}

// Enqueue queues events, waiting up to enqueueTimeout for space. It returns
// ErrShuttingDown after Shutdown and ErrQueueFull on timeout.
func (q *Queue) Enqueue(ctx context.Context, events []activity.Event) error {
	if len(events) == 0 {
		return nil
	}

	timer := time.NewTimer(enqueueTimeout)
	defer timer.Stop()

	for index := range events {
		err := q.send(ctx, &events[index], timer.C)
		if err != nil {
			q.reject(len(events) - index)

			return err
		}
	}

	return nil
}

// Shutdown stops accepting new activities and waits for the queued ones to
// be evaluated, until ctx expires. The workers' context is then cancelled.
//
// Proof: QUEUE-2 in _proofs/checks/webhook/queue/README.md.
func (q *Queue) Shutdown(ctx context.Context) error {
	q.closeOnce.Do(func() {
		close(q.done)

		// Waits out the sends already past the done check.
		q.intake.Lock()
		defer q.intake.Unlock()

		close(q.sealed)
	})

	drained := make(chan struct{})

	go func() {
		q.wg.Wait()
		close(drained)
	}()

	select {
	case <-drained:
		q.stopWorkers()

		return nil
	case <-ctx.Done():
		q.stopWorkers()

		return fmt.Errorf("timed out draining queued activity: %w", ctx.Err())
	}
}

// Stats returns a snapshot of the queue's counters.
func (q *Queue) Stats() QueueStats {
	return QueueStats{
		Accepted:  q.accepted.Load(),
		Processed: q.processed.Load(),
		Failed:    q.failed.Load(),
		Rejected:  q.rejected.Load(),
		Pending:   len(q.events),
	}
}

// send queues one activity unless the queue is shutting down.
func (q *Queue) send(ctx context.Context, event *activity.Event, timeout <-chan time.Time) error {
	q.intake.RLock()
	defer q.intake.RUnlock()

	// Checked before the send, as select picks randomly among ready cases.
	select {
	case <-q.done:
		return ErrShuttingDown
	default:
	}

	select {
	case q.events <- *event:
		q.accepted.Add(1)
		metrics.QueueActivities(metrics.QueueAccepted, 1)

		return nil
	case <-q.done:
		return ErrShuttingDown
	case <-ctx.Done():
		return fmt.Errorf("delivery abandoned before it could be queued: %w", ctx.Err())
	case <-timeout:
		return ErrQueueFull
	}
}

// reject counts n activities refused.
func (q *Queue) reject(n int) {
	q.rejected.Add(int64(n))
	metrics.QueueActivities(metrics.QueueRejected, n)
}

// stopWorkers cancels the workers' context, if Start was called.
func (q *Queue) stopWorkers() {
	if q.stopWork != nil {
		q.stopWork()
	}
}
