package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"

	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// SessionCookie is the cookie holding a session identifier. It carries the
// __Host- prefix, dropped when PublicURL is plain http (see cookieName).
const SessionCookie = hostPrefix + "gitlab_achievements_session"

// hostPrefix is the cookie name prefix browsers bind to the exact origin
// that set it.
const hostPrefix = "__Host-"

// bearerPrefix is the accepted Authorization scheme.
const bearerPrefix = "Bearer "

// Verifier resolves a GitLab credential to the identity behind it.
type Verifier interface {
	Verify(ctx context.Context, token string) (*gitlabclient.Identity, error)
}

// errNoCredential reports that the request carried nothing to authenticate
// with, as distinct from carrying something that turned out not to work.
var errNoCredential = errors.New("no credential presented")

const (
	// refreshMargin is how close to its expiry a session's access token is
	// renewed.
	refreshMargin = time.Minute
	// refreshTimeout bounds one renewal, which runs detached from the
	// request that started it (see refresh).
	refreshTimeout = 15 * time.Second
)

// Refresher renews a session's GitLab tokens from its refresh token. It
// returns errRefreshRejected when GitLab will not renew them at all.
type Refresher interface {
	refresh(ctx context.Context, refreshToken string) (sessionTokens, error)
}

// errRefreshRejected reports GitLab refusing a refresh token. The session
// is over.
var errRefreshRejected = errors.New("gitlab refused to renew the session")

// identityKey types the request-context key holding the caller's identity,
// so it cannot collide with a key set anywhere else.
type identityKey struct{}

// IdentityFrom returns the GitLab identity the request was authenticated
// as, if any. It is absent when authentication is disabled.
func IdentityFrom(ctx context.Context) (*gitlabclient.Identity, bool) {
	identity, ok := ctx.Value(identityKey{}).(*gitlabclient.Identity)

	return identity, ok
}

// authenticator turns a request's credential into a GitLab identity.
// Every authenticated caller may read everything the API serves.
type authenticator struct {
	verifier  Verifier
	sessions  *sessions
	refresher Refresher
	renewals  singleflight.Group
	// sessionCookie is the name SessionCookie goes by on this deployment.
	sessionCookie string
}

// middleware only passes requests carrying a credential GitLab accepts to
// next. A rejected credential answers 401, a verification failure 503.
func (a *authenticator) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		token, err := a.credential(req)
		if err != nil {
			a.rejectCredential(resp, err)

			return
		}

		identity, err := a.verifier.Verify(req.Context(), token)
		if err != nil {
			a.reject(resp, err)

			return
		}

		next.ServeHTTP(resp, req.WithContext(context.WithValue(req.Context(), identityKey{}, identity)))
	})
}

// reject answers a failed verification. GitLab's error is logged, not
// returned.
func (*authenticator) reject(resp http.ResponseWriter, err error) {
	if errors.Is(err, gitlabclient.ErrInvalidToken) {
		writeError(resp, http.StatusUnauthorized, "invalid credential")

		return
	}

	if errors.Is(err, ErrForbidden) {
		writeError(resp, http.StatusForbidden, "this GitLab account is not allowed to use this api")

		return
	}

	zap.L().Warn("failed to verify an api credential against gitlab", zap.Error(err))
	writeError(resp, http.StatusServiceUnavailable, "cannot verify credentials right now")
}

// rejectCredential answers a request whose credential could not be
// resolved: 401 when missing or for an unknown session, 503 on a database
// failure.
func (*authenticator) rejectCredential(resp http.ResponseWriter, err error) {
	if errors.Is(err, errNoCredential) || errors.Is(err, errNoSession) {
		writeError(resp, http.StatusUnauthorized, "authentication required")

		return
	}

	zap.L().Warn("failed to resolve an api credential", zap.Error(err))
	writeError(resp, http.StatusServiceUnavailable, "cannot verify credentials right now")
}

// credential returns the caller's GitLab token: from the Authorization
// header when present, or from the session cookie.
func (a *authenticator) credential(req *http.Request) (string, error) {
	header := req.Header.Get("Authorization")
	if header != "" {
		token, ok := strings.CutPrefix(header, bearerPrefix)
		if !ok || strings.TrimSpace(token) == "" {
			return "", fmt.Errorf("%w: malformed Authorization header", errNoCredential)
		}

		return token, nil
	}

	cookie, err := req.Cookie(a.sessionCookie)
	if err != nil {
		return "", errNoCredential
	}

	return a.sessionToken(req.Context(), cookie.Value)
}

// sessionToken returns the access token the session behind a cookie holds,
// renewing it first if it is about to run out.
func (a *authenticator) sessionToken(ctx context.Context, sessionID string) (string, error) {
	tokens, err := a.sessions.load(ctx, sessionID)
	if err != nil {
		return "", err
	}

	if a.refresher != nil && tokens.RefreshToken != "" && tokens.expiresWithin(refreshMargin) {
		renewed, refreshErr := a.refresh(ctx, sessionID)

		switch {
		case refreshErr == nil:
			tokens = renewed
		case errors.Is(refreshErr, errNoSession) || !time.Now().Before(tokens.Expiry):
			return "", refreshErr
		default:
			// The current token usually still works: use it and retry the
			// renewal on the next request.
			zap.L().Warn("failed to renew a session, using its current token meanwhile", zap.Error(refreshErr))
		}
	}

	return tokens.AccessToken, nil
}

// refresh renews a session's tokens, sharing one renewal among concurrent
// requests, since GitLab refresh tokens are single-use. The renewal runs
// detached from the request's cancellation and reloads the session first.
func (a *authenticator) refresh(ctx context.Context, sessionID string) (sessionTokens, error) {
	renewed, err, _ := a.renewals.Do(sessionKey(sessionID), func() (any, error) {
		renewCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
		defer cancel()

		current, err := a.sessions.load(renewCtx, sessionID)
		if err != nil {
			return nil, err
		}

		if !current.expiresWithin(refreshMargin) {
			return current, nil
		}

		tokens, err := a.refresher.refresh(renewCtx, current.RefreshToken)
		if errors.Is(err, errRefreshRejected) {
			zap.L().Info("gitlab refused to renew a session, ending it", zap.Error(err))

			destroyErr := a.sessions.destroy(renewCtx, sessionID)
			if destroyErr != nil {
				zap.L().Warn("failed to delete a session gitlab refused to renew", zap.Error(destroyErr))
			}

			return nil, errNoSession
		}

		if err != nil {
			return nil, fmt.Errorf("failed to renew session: %w", err)
		}

		// Saving failures are logged; the session store keeps the new tokens
		// until it can write them (see sessions.update).
		err = a.sessions.update(renewCtx, sessionID, tokens)
		if err != nil {
			zap.L().Warn("renewed a session but failed to save its tokens, holding them until it can", zap.Error(err))
		}

		return tokens, nil
	})
	if err != nil {
		return sessionTokens{}, err //nolint:wrapcheck // wrapped inside the shared call
	}

	tokens, ok := renewed.(sessionTokens)
	if !ok {
		return sessionTokens{}, errors.New("session renewal returned no tokens")
	}

	return tokens, nil
}
