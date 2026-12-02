// Package api serves the app's read API: users' EXP totals, criteria
// counters and achievement tiers, and leaderboards. Data is read from the
// local database only.
//
// Authentication is optional (see config.APIAuth). When enabled, callers
// present a GitLab personal access token or OAuth access token, or a session
// cookie from the OAuth flow in oauth.go, verified against GitLab (see
// Verifier).
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
)

// PruneInterval is how often the serving process should call PruneSessions.
const PruneInterval = pruneInterval

const (
	// PathPrefix is the subtree the read API is served under.
	PathPrefix = "/api/v1/"
	// OAuthPathPrefix is the subtree the OAuth login flow is served under.
	OAuthPathPrefix = "/oauth/"

	// defaultLeaderboardLimit is how many users the leaderboard returns
	// when the caller doesn't say.
	defaultLeaderboardLimit = 10
	// maxLeaderboardLimit caps the leaderboard limit parameter.
	maxLeaderboardLimit = 100
)

// API serves the read endpoints and the OAuth login flow.
type API struct {
	exclusions Exclusions
	store      *store
	oauth      *oauthFlow
	auth       *authenticator
	sessions   *sessions
	mux        *http.ServeMux
	icons      map[string]icon
	instance   Instance
}

// Options configures an API.
type Options struct {
	// Verifier resolves caller credentials to GitLab identities. Nil serves
	// the API unauthenticated.
	Verifier Verifier
	// OAuth configures the login flow. Nil disables it.
	OAuth *OAuthOptions
	// Exclusions backs the opt-out endpoints. Nil answers them 404.
	Exclusions Exclusions
	// IsMember restricts the API to members of one GitLab group and instance
	// administrators. Nil admits any GitLab user.
	IsMember MembershipChecker
	// SessionSecret keys the encryption of the GitLab tokens sessions hold.
	// Empty uses a random key.
	SessionSecret string
	// Instance is what /instance reports about the deployment.
	Instance Instance
	// SessionLifetime is how long a browser stays logged in; zero means
	// config.DefaultSessionLifetime.
	SessionLifetime time.Duration
	// IdentityCacheTTL is how long a verified credential is trusted without
	// asking GitLab again; zero or less disables the cache.
	IdentityCacheTTL time.Duration
}

// New builds an API reading from conn.
func New(conn *gorm.DB, opts *Options) (*API, error) {
	sessionStore, err := newSessionStore(conn, opts)
	if err != nil {
		return nil, err
	}

	api := &API{
		store:      &store{conn: conn},
		sessions:   sessionStore,
		mux:        http.NewServeMux(),
		exclusions: opts.Exclusions,
		icons:      loadIcons(),
		instance:   opts.Instance,
	}

	if opts.Verifier != nil {
		verifier := opts.Verifier
		if opts.IsMember != nil {
			verifier = &authorizingVerifier{inner: verifier, isMember: opts.IsMember}
		}

		verifier = newCachingVerifier(verifier, opts.IdentityCacheTTL)

		api.auth = &authenticator{verifier: verifier, sessions: sessionStore, sessionCookie: SessionCookie}

		if opts.OAuth != nil {
			api.oauth = newOAuthFlow(opts.OAuth, sessionStore, verifier)
			api.auth.refresher = api.oauth
			api.auth.sessionCookie = api.oauth.cookieName(SessionCookie)
		}
	}

	api.routes()

	return api, nil
}

// newSessionStore builds the session store with its token encryption.
func newSessionStore(conn *gorm.DB, opts *Options) (*sessions, error) {
	secret := opts.SessionSecret
	if secret == "" {
		random, err := randomToken()
		if err != nil {
			return nil, fmt.Errorf("failed to generate a session key: %w", err)
		}

		secret = random
	}

	tokenSealer, err := newSealer(secret)
	if err != nil {
		return nil, err
	}

	lifetime := opts.SessionLifetime
	if lifetime <= 0 {
		lifetime = config.DefaultSessionLifetime
	}

	return &sessions{conn: conn, sealer: tokenSealer, lifetime: lifetime}, nil
}

// Handler returns the API's routes.
// Handler returns the API's routes, with cross-origin protection for
// state-changing requests (http.CrossOriginProtection).
func (a *API) Handler() http.Handler {
	return http.NewCrossOriginProtection().Handler(a.mux)
}

// PruneSessions deletes expired sessions and returns how many were
// deleted.
func (a *API) PruneSessions(ctx context.Context) (int64, error) {
	return a.sessions.prune(ctx)
}

// routes registers the API's endpoints. The read endpoints are behind
// authentication when configured; the OAuth routes and the achievement icon
// are public.
func (a *API) routes() {
	read := http.NewServeMux()
	read.HandleFunc("GET "+PathPrefix+"users/{ref}", a.handleUser)
	read.HandleFunc("GET "+PathPrefix+"users/{ref}/exp", a.handleUserEXP)
	read.HandleFunc("GET "+PathPrefix+"leaderboard", a.handleLeaderboard)
	read.HandleFunc("GET "+PathPrefix+"leaderboard/criteria/{criteria}", a.handleCriteriaLeaderboard)
	read.HandleFunc("GET "+PathPrefix+"achievements", a.handleAchievements)
	read.HandleFunc("GET "+MePath, a.handleMe)
	read.HandleFunc("GET "+InstancePath, a.handleInstance)
	a.optOutRoutes(read)

	a.mux.Handle(PathPrefix, a.protect(read))
	a.mux.HandleFunc("GET "+PathPrefix+"achievements/{criteria}/icon", a.handleAchievementIcon)

	if a.oauth != nil {
		a.oauth.routes(a.mux)
	}
}

// protect wraps the read endpoints in authentication, or leaves them open
// when none is configured.
func (a *API) protect(next http.Handler) http.Handler {
	if a.auth == nil {
		return next
	}

	return a.auth.middleware(next)
}

// fail answers a store error: 404 for an unknown user or criteria, 500
// otherwise, logging the error.
func (*API) fail(resp http.ResponseWriter, req *http.Request, err error) {
	if errors.Is(err, ErrUserUnknown) {
		writeError(resp, http.StatusNotFound, "no activity recorded for this user")

		return
	}

	if errors.Is(err, ErrCriteriaUnknown) {
		writeError(resp, http.StatusNotFound, "no such criteria")

		return
	}

	zap.L().Error("failed to serve an api request",
		zap.String("path", req.URL.Path),
		zap.Error(err),
	)
	writeError(resp, http.StatusInternalServerError, "internal error")
}

// writeJSON answers 200 with payload as JSON. Encoding failures are
// logged.
func (*API) writeJSON(resp http.ResponseWriter, payload any) {
	resp.Header().Set("Content-Type", "application/json; charset=utf-8")
	resp.WriteHeader(http.StatusOK)

	err := json.NewEncoder(resp).Encode(payload)
	if err != nil {
		zap.L().Warn("failed to write an api response body", zap.Error(err))
	}
}

// errorBody is the JSON body of every error response.
type errorBody struct {
	Error string `json:"error"`
}

// writeError answers with a JSON error document.
func writeError(resp http.ResponseWriter, status int, message string) {
	resp.Header().Set("Content-Type", "application/json; charset=utf-8")
	resp.WriteHeader(status)

	err := json.NewEncoder(resp).Encode(errorBody{Error: message})
	if err != nil {
		zap.L().Debug("failed to write an api error body", zap.Error(err))
	}
}
