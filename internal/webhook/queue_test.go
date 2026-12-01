package webhook

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// countingProcessor records every activity it is handed and can be made to
// fail a fixed number of times first.
type countingProcessor struct {
	failAlways error
	block      chan struct{}
	seen       []activity.Event
	attempts   int
	failFirst  int
	mu         sync.Mutex
}

func (c *countingProcessor) Process(_ context.Context, event *activity.Event) error {
	if c.block != nil {
		<-c.block
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.attempts++

	if c.failAlways != nil {
		return c.failAlways
	}

	if c.attempts <= c.failFirst {
		return errors.New("transient failure")
	}

	c.seen = append(c.seen, *event)

	return nil
}

func (c *countingProcessor) processed() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.seen)
}

func (c *countingProcessor) tries() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.attempts
}

func testEvent(key string) activity.Event {
	return activity.Event{
		Kind: activity.KindPush, DedupKey: key, ActorID: 10, ProjectID: 1,
		OccurredAt: time.Now(),
	}
}

// drain shuts a queue down and waits for it, failing the test if it can't.
func drain(t *testing.T, queue *Queue) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := queue.Shutdown(ctx)
	if err != nil {
		t.Fatalf("expected the queue to drain, got: %v", err)
	}
}

func TestQueue_EvaluatesWhatItAccepts(t *testing.T) {
	t.Parallel()

	processor := &countingProcessor{}
	queue := NewQueue(processor, Options{Workers: 1})
	queue.Start(t.Context())

	err := queue.Enqueue(t.Context(), []activity.Event{testEvent("a"), testEvent("b")})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	drain(t, queue)

	if processor.processed() != 2 {
		t.Errorf("expected both activities to be evaluated, got %d", processor.processed())
	}
}

func TestQueue_AcceptingIsIndependentOfEvaluating(t *testing.T) {
	t.Parallel()

	// The whole point of the queue: a slow engine must not make GitLab wait.
	processor := &countingProcessor{block: make(chan struct{})}
	queue := NewQueue(processor, Options{Workers: 1})
	queue.Start(t.Context())

	accepted := make(chan error, 1)

	go func() {
		accepted <- queue.Enqueue(t.Context(), []activity.Event{testEvent("a")})
	}()

	select {
	case err := <-accepted:
		if err != nil {
			t.Errorf("expected the delivery to be accepted, got: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected accepting a delivery not to wait on the engine")
	}

	close(processor.block)
	drain(t, queue)
}

func TestQueue_RetriesATransientFailure(t *testing.T) {
	t.Parallel()

	processor := &countingProcessor{failFirst: 2}
	queue := NewQueue(processor, Options{Workers: 1, MaxAttempts: 4, RetryBackoff: time.Millisecond})
	queue.Start(t.Context())

	err := queue.Enqueue(t.Context(), []activity.Event{testEvent("a")})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	drain(t, queue)

	if processor.processed() != 1 {
		t.Errorf("expected the activity to succeed on retry, got %d processed", processor.processed())
	}

	if processor.tries() != 3 {
		t.Errorf("expected 3 attempts (2 failures then success), got %d", processor.tries())
	}
}

func TestQueue_GivesUpAfterMaxAttempts(t *testing.T) {
	t.Parallel()

	processor := &countingProcessor{failAlways: errors.New("database gone")}
	queue := NewQueue(processor, Options{Workers: 1, MaxAttempts: 3, RetryBackoff: time.Millisecond})
	queue.Start(t.Context())

	err := queue.Enqueue(t.Context(), []activity.Event{testEvent("a")})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	drain(t, queue)

	if processor.tries() != 3 {
		t.Errorf("expected exactly 3 attempts, got %d", processor.tries())
	}

	if stats := queue.Stats(); stats.Failed != 1 {
		t.Errorf("expected the give-up to be counted so it isn't silent, got %+v", stats)
	}
}

func TestQueue_RefusesWhenFullRatherThanDropping(t *testing.T) {
	t.Parallel()

	// A blocked worker plus a size-1 queue means the second activity has
	// nowhere to go.
	processor := &countingProcessor{block: make(chan struct{})}
	queue := NewQueue(processor, Options{Workers: 1, Size: 1})
	queue.Start(t.Context())

	// Fill the worker and the buffer.
	err := queue.Enqueue(t.Context(), []activity.Event{testEvent("a"), testEvent("b")})
	if err != nil {
		t.Fatalf("expected the first activities to be accepted, got: %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	t.Cleanup(cancel)

	err = queue.Enqueue(ctx, []activity.Event{testEvent("c")})
	if err == nil {
		t.Error("expected a full queue to refuse rather than silently drop the activity")
	}

	if stats := queue.Stats(); stats.Rejected != 1 {
		t.Errorf("expected the refusal to be counted, got %+v", stats)
	}

	close(processor.block)
	drain(t, queue)
}

func TestQueue_EmptyEnqueueIsANoOp(t *testing.T) {
	t.Parallel()

	queue := NewQueue(&countingProcessor{}, Options{Workers: 1})
	queue.Start(t.Context())

	err := queue.Enqueue(t.Context(), nil)
	if err != nil {
		t.Errorf("expected no error, got: %v", err)
	}

	drain(t, queue)
}
