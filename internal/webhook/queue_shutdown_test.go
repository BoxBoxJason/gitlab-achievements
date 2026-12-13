package webhook

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

func TestQueue_RefusesOnceShutdownHasBegun(t *testing.T) {
	t.Parallel()

	processor := &countingProcessor{}
	queue := NewQueue(processor, Options{Workers: 1})
	queue.Start(t.Context())

	drain(t, queue)

	err := queue.Enqueue(t.Context(), []activity.Event{testEvent("a")})
	if !errors.Is(err, ErrShuttingDown) {
		t.Errorf("expected a delivery arriving during shutdown to be refused, got: %v", err)
	}
}

func TestQueue_ShutdownDoesNotPanicOnAnInFlightDelivery(t *testing.T) {
	t.Parallel()

	// Shutdown must not close the events channel out from under a request
	// still being served, which would panic the whole server.
	processor := &countingProcessor{}
	queue := NewQueue(processor, Options{Workers: 2})
	queue.Start(t.Context())

	var wg sync.WaitGroup

	for range 20 {
		wg.Go(func() {
			err := queue.Enqueue(t.Context(), []activity.Event{testEvent("a")})
			if err != nil && !errors.Is(err, ErrShuttingDown) {
				t.Error(err)
			}
		})
	}

	drain(t, queue)
	wg.Wait()
}

func TestQueue_DrainsWhatItAlreadyAcceptedOnShutdown(t *testing.T) {
	t.Parallel()

	// GitLab has already been told these deliveries succeeded and will not
	// send them again, so a rolling restart must not discard them.
	processor := &countingProcessor{}
	queue := NewQueue(processor, Options{Workers: 1, Size: 64})

	events := make([]activity.Event, 0, 32)
	for i := range 32 {
		events = append(events, testEvent(string(rune('a'+i))))
	}

	err := queue.Enqueue(t.Context(), events)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	queue.Start(t.Context())
	drain(t, queue)

	if processor.processed() != 32 {
		t.Errorf("expected everything already accepted to be evaluated, got %d of 32", processor.processed())
	}
}

func TestQueue_DrainsWhatItAcceptedEvenWhenTheProcessIsAlreadySignalled(t *testing.T) {
	t.Parallel()

	// The workers' context is cancelled before the drain starts, as on
	// SIGTERM.
	processor := &countingProcessor{}
	queue := NewQueue(processor, Options{Workers: 4, Size: 1024})

	// Whatever the workers run on, it must survive the signal that begins
	// shutdown; the queue is drained by Shutdown, not by cancellation.
	workerCtx := t.Context()

	queue.Start(workerCtx)

	events := make([]activity.Event, 0, 500)
	for i := range 500 {
		events = append(events, testEvent(strconv.Itoa(i)))
	}

	err := queue.Enqueue(context.Background(), events)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	// SIGTERM: the context the rest of the process runs on is cancelled.
	signalCtx, signal := context.WithCancel(context.Background())
	signal()
	<-signalCtx.Done()

	drain(t, queue)

	stats := queue.Stats()
	if stats.Pending != 0 {
		t.Errorf("expected nothing left queued after a successful drain, got %d", stats.Pending)
	}

	if processor.processed() != 500 {
		t.Errorf("expected everything already accepted to be evaluated, got %d of 500", processor.processed())
	}
}

func TestQueue_ShutdownIsSafeToCallTwice(t *testing.T) {
	t.Parallel()

	queue := NewQueue(&countingProcessor{}, Options{Workers: 1})
	queue.Start(t.Context())

	drain(t, queue)
	drain(t, queue)
}

func TestQueue_StopsRetryingWhenTheProcessIsGoingAway(t *testing.T) {
	t.Parallel()

	// A queue that cannot make progress stops at the Shutdown deadline.
	processor := &countingProcessor{failAlways: errors.New("database gone")}
	queue := NewQueue(processor, Options{Workers: 1, MaxAttempts: 100, RetryBackoff: time.Minute})

	queue.Start(t.Context())

	err := queue.Enqueue(context.Background(), []activity.Event{testEvent("a")})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	// Give the worker a moment to pick the activity up and start failing.
	time.Sleep(50 * time.Millisecond)

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	t.Cleanup(shutdownCancel)

	started := time.Now()

	err = queue.Shutdown(shutdownCtx)
	if err == nil {
		t.Fatal("expected shutdown to report the activity it could not evaluate in time")
	}

	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("expected shutdown to be bounded by its own deadline, took %v", elapsed)
	}
}

func TestQueue_KeepsDrainingAfterTheContextItWasStartedOnIsCancelled(t *testing.T) {
	t.Parallel()

	// Cancelling the context Start was given does not stop the workers.
	processor := &countingProcessor{}
	queue := NewQueue(processor, Options{Workers: 2, Size: 256})

	ctx, cancel := context.WithCancel(context.Background())
	queue.Start(ctx)

	// SIGTERM lands before anything has been enqueued, let alone evaluated.
	cancel()

	events := make([]activity.Event, 0, 128)
	for i := range 128 {
		events = append(events, testEvent(strconv.Itoa(i)))
	}

	err := queue.Enqueue(context.Background(), events)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	drain(t, queue)

	if processor.processed() != 128 {
		t.Errorf("expected the drain to outlive the cancelled start context, got %d of 128", processor.processed())
	}
}

// shutdownDuringSend shuts the queue down when Enqueue's select evaluates the
// context's Done channel: after the done check and before the send.
type shutdownDuringSend struct {
	context.Context //nolint:containedctx // wraps a context to intercept Done

	shutdown func()
}

func (c shutdownDuringSend) Done() <-chan struct{} {
	c.shutdown()

	return nil
}

func TestQueue_EvaluatesAnActivityAcceptedWhileShuttingDown(t *testing.T) {
	t.Parallel()

	processor := activity.ProcessorFunc(func(context.Context, *activity.Event) error { return nil })

	// select picks at random between the send and the closed done channel.
	for range 100 {
		queue := NewQueue(processor, Options{Workers: 1})
		queue.Start(t.Context())

		done := make(chan error, 1)
		ctx := shutdownDuringSend{Context: t.Context(), shutdown: func() {
			go func() { done <- queue.Shutdown(context.Background()) }()

			time.Sleep(time.Millisecond)
		}}

		// Accepted or refused, what was accepted must be processed.
		enqueueErr := queue.Enqueue(ctx, make([]activity.Event, 1))
		if enqueueErr != nil && !errors.Is(enqueueErr, ErrShuttingDown) {
			t.Fatalf("unexpected error: %v", enqueueErr)
		}

		err := <-done
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		stats := queue.Stats()
		if stats.Processed != stats.Accepted {
			t.Fatalf("accepted %d but processed %d", stats.Accepted, stats.Processed)
		}
	}
}
