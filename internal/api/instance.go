package api

import (
	"net/http"
)

// InstancePath is where a frontend learns what this deployment is attached
// to.
const InstancePath = PathPrefix + "instance"

// Instance describes the deployment: the GitLab instance it mirrors and
// the app version.
type Instance struct {
	GitLabURL string `json:"gitlab_url"`
	Version   string `json:"version"`
}

// handleInstance serves the deployment's description.
func (a *API) handleInstance(resp http.ResponseWriter, _ *http.Request) {
	a.writeJSON(resp, a.instance)
}
