package gitlabclient

import (
	"errors"
	"net/http"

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
