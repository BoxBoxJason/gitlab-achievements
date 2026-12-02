// Package gitlabclient talks to a GitLab instance over its REST and GraphQL
// APIs.
//
// ReadClient wraps a read_api-scoped token and only exposes read operations.
// WriteClient wraps an api-scoped token and only exposes the mutations this
// app needs. Neither exposes the underlying *gitlab.Client.
//
// Requests answered with 429 or 5xx are retried by client-go, honoring
// Retry-After. WriteClient only retries a 5xx for idempotent methods.
package gitlabclient

import (
	"fmt"
	"net/http"

	"github.com/hashicorp/go-cleanhttp"
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
)

// ReadClient talks to GitLab using a read_api-scoped token.
type ReadClient struct {
	raw *gitlab.Client
}

// WriteClient talks to GitLab using an api-scoped token.
type WriteClient struct {
	raw *gitlab.Client
}

// NewReadClient builds a ReadClient for the GitLab instance at baseURL,
// authenticating with token.
func NewReadClient(baseURL, token string, opts ...gitlab.ClientOptionFunc) (*ReadClient, error) {
	raw, err := newRawClient(baseURL, token, "read", opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to build gitlab read client: %w", err)
	}

	return &ReadClient{raw: raw}, nil
}

// NewWriteClient builds a WriteClient for the GitLab instance at baseURL,
// authenticating with token. A 5xx is only retried for idempotent methods; a
// 429 is retried for every method.
func NewWriteClient(baseURL, token string, opts ...gitlab.ClientOptionFunc) (*WriteClient, error) {
	opts = append([]gitlab.ClientOptionFunc{gitlab.WithOnlyIdempotentRetries()}, opts...)

	raw, err := newRawClient(baseURL, token, "write", opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to build gitlab write client: %w", err)
	}

	return &WriteClient{raw: raw}, nil
}

// newRawClient builds the underlying client, its requests counted under
// name in the GitLab request metrics. Options in opts take precedence.
func newRawClient(baseURL, token, name string, opts ...gitlab.ClientOptionFunc) (*gitlab.Client, error) {
	defaults := []gitlab.ClientOptionFunc{
		gitlab.WithHTTPClient(&http.Client{Transport: metrics.Transport(name, cleanhttp.DefaultPooledTransport())}),
		gitlab.WithBaseURL(baseURL),
	}

	allOpts := make([]gitlab.ClientOptionFunc, 0, len(defaults)+len(opts))
	allOpts = append(allOpts, defaults...)
	allOpts = append(allOpts, opts...)

	raw, err := gitlab.NewClient(token, allOpts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create gitlab client: %w", err)
	}

	return raw, nil
}
