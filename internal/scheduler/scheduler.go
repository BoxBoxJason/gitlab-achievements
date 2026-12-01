// Package scheduler runs a function on a fixed interval until its context
// is cancelled.
package scheduler

import (
	"context"
	"time"
)

// Every calls task once per interval until ctx is cancelled, starting one
// interval after the call. Errors returned by task are passed to onError
// and do not stop the loop.
func Every(ctx context.Context, interval time.Duration, task func(context.Context) error, onError func(error)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := task(ctx)
			if err != nil && onError != nil {
				onError(err)
			}
		}
	}
}
