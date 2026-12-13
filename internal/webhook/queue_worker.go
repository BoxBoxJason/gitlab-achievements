package webhook

import (
	"context"
	"time"

	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
)

// work evaluates activities until shutdown is signalled and the queue has
// been emptied, or ctx is cancelled.
func (q *Queue) work(ctx context.Context) {
	for {
		select {
		case event := <-q.events:
			q.evaluate(ctx, &event)
		case <-q.sealed:
			q.drain(ctx)

			return
		case <-ctx.Done():
			return
		}
	}
}

// drain evaluates whatever is still queued.
func (q *Queue) drain(ctx context.Context) {
	for {
		select {
		case event := <-q.events:
			q.evaluate(ctx, &event)
		case <-ctx.Done():
			return
		default:
			return
		}
	}
}

// evaluate hands one activity to the processor, retrying failures with
// exponential backoff, and logs it with its dedup key if every attempt
// fails.
func (q *Queue) evaluate(ctx context.Context, event *activity.Event) {
	backoff := q.opts.RetryBackoff
	start := time.Now()

	defer func() {
		metrics.QueueEvaluation(time.Since(start))
	}()

	var err error

	for attempt := 1; attempt <= q.opts.MaxAttempts; attempt++ {
		err = q.processor.Process(ctx, event)
		if err == nil {
			q.processed.Add(1)
			metrics.QueueActivities(metrics.QueueProcessed, 1)

			return
		}

		// A cancelled context stops the retries.
		if ctx.Err() != nil {
			break
		}

		if attempt < q.opts.MaxAttempts {
			zap.L().Debug("retrying activity evaluation",
				zap.String("dedup_key", event.DedupKey),
				zap.Int("attempt", attempt),
				zap.Error(err),
			)

			if !sleep(ctx, backoff) {
				break
			}

			backoff *= 2
		}
	}

	q.failed.Add(1)
	metrics.QueueActivities(metrics.QueueFailed, 1)
	zap.L().Error("dropping activity after repeated evaluation failures, it can be replayed by its dedup key",
		zap.String("dedup_key", event.DedupKey),
		zap.String("kind", string(event.Kind)),
		zap.Int64("actor_id", event.ActorID),
		zap.Int64("project_id", event.ProjectID),
		zap.Error(err),
	)
}

// sleep waits for d, reporting false if ctx was cancelled first.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
