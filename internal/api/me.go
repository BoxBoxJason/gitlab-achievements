package api

import (
	"errors"
	"net/http"
)

// MePath is where a signed-in caller learns who they are.
const MePath = PathPrefix + "me"

// Me is the caller's identity, and their record when they have one. Record
// is null for an unknown or excluded user.
type Me struct {
	Record        *Detail       `json:"record"`
	Participation *OptOutStatus `json:"participation,omitempty"`
	Username      string        `json:"username"`
	AvatarURL     string        `json:"avatar_url"`
	GitLabUserID  int64         `json:"gitlab_user_id"`
}

// handleMe serves the caller's identity. It answers 404 when
// authentication is disabled.
func (a *API) handleMe(resp http.ResponseWriter, req *http.Request) {
	identity, ok := IdentityFrom(req.Context())
	if !ok {
		writeError(resp, http.StatusNotFound, "there is no signing in on this instance (API_AUTH=none)")

		return
	}

	caller := Me{Username: identity.Username, AvatarURL: identity.AvatarURL, GitLabUserID: identity.ID}

	detail, err := a.store.DetailByGitLabID(req.Context(), identity.ID)

	switch {
	case err == nil:
		caller.Record = detail
	case !errors.Is(err, ErrUserUnknown):
		a.fail(resp, req, err)

		return
	default:
	}

	if a.exclusions != nil {
		standing, statusErr := a.exclusions.Status(req.Context(), identity.ID, identity.Username)
		if statusErr != nil {
			a.fail(resp, req, statusErr)

			return
		}

		caller.Participation = participation(a.exclusions, &standing)
	}

	a.writeJSON(resp, caller)
}
