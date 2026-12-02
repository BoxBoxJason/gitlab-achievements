package httpserver

import (
	"context"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// cachedCheckTimeout bounds a shared check run, which does not inherit the
// triggering request's cancellation.
const cachedCheckTimeout = 5 * time.Second

// Cached wraps check so it runs at most once per ttl. Concurrent callers
// share one run, and callers within ttl of it get its result, failure
// included.
func Cached(check Checker, ttl time.Duration) Checker {
	cached := &cachedChecker{check: check, ttl: ttl, now: time.Now}

	return cached.run
}

// cachedChecker holds the last result of a check.
type cachedChecker struct {
	checkedAt time.Time
	err       error
	check     Checker
	now       func() time.Time
	group     singleflight.Group
	ttl       time.Duration
	mu        sync.Mutex
	checked   bool
}

// run returns the cached result, or runs the check.
func (c *cachedChecker) run(ctx context.Context) error {
	if err, ok := c.recent(); ok {
		return err
	}

	result := c.group.DoChan("", func() (any, error) {
		if err, ok := c.recent(); ok {
			return nil, err
		}

		checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cachedCheckTimeout)
		defer cancel()

		err := c.check(checkCtx)

		c.mu.Lock()
		c.checkedAt, c.err, c.checked = c.now(), err, true
		c.mu.Unlock()

		return nil, err
	})

	select {
	case shared := <-result:
		return shared.Err
	case <-ctx.Done():
		return ctx.Err() //nolint:wrapcheck // the caller's own cancellation, reported as is
	}
}

// recent returns the last answer when it is younger than ttl.
func (c *cachedChecker) recent() (error, bool) { //nolint:revive // the error is the cached answer, not this call's failure
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.checked || c.now().Sub(c.checkedAt) >= c.ttl {
		return nil, false
	}

	return c.err, true
}
