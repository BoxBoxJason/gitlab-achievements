package gitlabclient

import (
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"golang.org/x/time/rate"
)

// WithRateLimit caps how fast a client issues requests, blocking until the
// request's context expires when the cap is reached. It replaces client-go's
// default limiter. burst is clamped to at least 1.
func WithRateLimit(perSecond float64, burst int) gitlab.ClientOptionFunc {
	return gitlab.WithCustomLimiter(rate.NewLimiter(rate.Limit(perSecond), max(burst, 1)))
}
