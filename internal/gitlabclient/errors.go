package gitlabclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// IsNotFound reports whether err represents a 404 response from GitLab.
func IsNotFound(err error) bool {
	return errors.Is(err, gitlab.ErrNotFound)
}

// IsPermissionError reports whether err is a 401 or 403 response.
func IsPermissionError(err error) bool {
	return gitlab.HasStatusCode(err, http.StatusUnauthorized) ||
		gitlab.HasStatusCode(err, http.StatusForbidden)
}

// IsTransient reports whether err is likely to succeed if retried later: a
// 429 or 5xx response, or a network-level failure.
func IsTransient(err error) bool {
	if err == nil {
		return false
	}

	if errResp, ok := errors.AsType[*gitlab.ErrorResponse](err); ok {
		return errResp.StatusCode == http.StatusTooManyRequests || errResp.StatusCode >= http.StatusInternalServerError
	}

	if errors.Is(err, gitlab.ErrNotFound) {
		return false
	}

	if errors.Is(err, context.Canceled) {
		return false
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}

	_, ok := errors.AsType[*url.Error](err)

	return ok
}

// MutationError wraps the messages returned in a GraphQL mutation payload's
// `errors` field, alongside a 200 OK response.
type MutationError struct {
	Mutation string
	Messages []string
}

func (e *MutationError) Error() string {
	return fmt.Sprintf("%s: %s", e.Mutation, strings.Join(e.Messages, "; "))
}
