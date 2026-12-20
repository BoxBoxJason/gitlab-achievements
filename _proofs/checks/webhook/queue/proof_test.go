//proof:target internal/webhook

package webhook

import (
	"context"
	"errors"
	"math/rand/v2"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// queueProcessor records every key it evaluates, failing those the fail
// function picks.
type queueProcessor struct {
	fail func(key string) bool
	seen map[string]int
	mu   sync.Mutex
}

func (p *queueProcessor) Process(_ context.Context, event *activity.Event) error {
	time.Sleep(time.Duration(len(event.DedupKey)%3) * 100 * time.Microsecond)

	p.mu.Lock()
	defer p.mu.Unlock()

	p.seen[event.DedupKey]++

	if p.fail(event.DedupKey) {
		return errors.New("evaluation failed")
	}

	return nil
}

// TestProofQueue checks QUEUE-1 and QUEUE-2: producers deliver concurrently
// while Shutdown runs, and once it returns every activity Enqueue accepted
// was evaluated, as processed or failed, and none is left queued.
func TestProofQueue(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(57, 58))

	for run := range 60 {
		failing := random.IntN(5)
		processor := &queueProcessor{
			seen: map[string]int{},
			fail: func(key string) bool { return failing > 0 && len(key)%failing == 0 },
		}
		queue := NewQueue(processor, Options{
			Size: 1 + random.IntN(16), Workers: 1 + random.IntN(4), MaxAttempts: 1 + random.IntN(3), RetryBackoff: time.Microsecond,
		})
		queue.Start(t.Context())

		var (
			wg       sync.WaitGroup
			mu       sync.Mutex
			accepted = map[string]bool{}
		)

		for producer := range 1 + random.IntN(8) {
			batches := 1 + random.IntN(30)
			size := 1 + random.IntN(5)

			wg.Go(func() {
				for batch := range batches {
					events := make([]activity.Event, size)
					for i := range events {
						events[i] = activity.Event{DedupKey: strconv.Itoa(run) + ":" + strconv.Itoa(producer) + ":" + strconv.Itoa(batch) + ":" + strconv.Itoa(i)}
					}

					err := queue.Enqueue(t.Context(), events)
					if err != nil && !errors.Is(err, ErrShuttingDown) && !errors.Is(err, ErrQueueFull) {
						t.Error(err)
					}

					if err == nil {
						mu.Lock()
						for _, event := range events {
							accepted[event.DedupKey] = true
						}
						mu.Unlock()
					}
				}
			})
		}

		time.Sleep(time.Duration(random.IntN(3000)) * time.Microsecond)

		err := queue.Shutdown(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		stats := queue.Stats()
		wg.Wait()

		if stats.Pending != 0 || stats.Processed+stats.Failed != stats.Accepted {
			t.Fatalf("run %d: after shutdown %+v", run, stats)
		}

		processor.mu.Lock()

		if int64(len(processor.seen)) != stats.Accepted {
			t.Fatalf("run %d: %d activities evaluated, %d accepted", run, len(processor.seen), stats.Accepted)
		}

		for key := range accepted {
			if processor.seen[key] == 0 {
				t.Fatalf("run %d: accepted %q was never evaluated", run, key)
			}
		}

		processor.mu.Unlock()

		after := queue.Stats()
		after.Rejected = stats.Rejected

		if after != stats {
			t.Fatalf("run %d: activity was accepted after shutdown returned: %+v then %+v", run, stats, after)
		}
	}
}
