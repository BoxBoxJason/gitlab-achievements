package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.uber.org/zap"
	"golang.org/x/oauth2"
)

// refresh renews a session's tokens with GitLab, for the authenticator.
func (f *oauthFlow) refresh(ctx context.Context, refreshToken string) (sessionTokens, error) {
	// An expired token makes the token source refresh.
	stale := &oauth2.Token{RefreshToken: refreshToken, Expiry: time.Unix(0, 0)}

	token, err := f.config.TokenSource(f.tokenContext(ctx), stale).Token()
	if err != nil {
		var retrieve *oauth2.RetrieveError
		if errors.As(err, &retrieve) && refreshRefused(retrieve) {
			return sessionTokens{}, fmt.Errorf("%w: %s", errRefreshRejected, retrieve.ErrorCode)
		}

		if errors.As(err, &retrieve) && clientRejected(retrieve) {
			zap.L().Error("gitlab rejected this app's oauth client while renewing a session; "+
				"check oauth-client-id and oauth-client-secret against the application on gitlab",
				zap.String("error", retrieve.ErrorCode))
		}

		return sessionTokens{}, fmt.Errorf("failed to refresh the session token: %w", err)
	}

	return tokensOf(token), nil
}

// refreshRefused reports whether GitLab's answer to a refresh means the
// refresh token is no longer valid: invalid_grant, or a 400 without an error
// code. Client authentication failures are not.
func refreshRefused(retrieve *oauth2.RetrieveError) bool {
	if retrieve.ErrorCode == "invalid_grant" {
		return true
	}

	return retrieve.ErrorCode == "" && retrieve.Response != nil &&
		retrieve.Response.StatusCode == http.StatusBadRequest
}

// clientRejected reports whether GitLab refused a refresh because of this
// app's OAuth client rather than the session's refresh token.
func clientRejected(retrieve *oauth2.RetrieveError) bool {
	if retrieve.ErrorCode == "invalid_client" || retrieve.ErrorCode == "unauthorized_client" {
		return true
	}

	return retrieve.Response != nil && retrieve.Response.StatusCode == http.StatusUnauthorized
}

// tokenContext returns ctx carrying the HTTP client the oauth2 library
// uses for GitLab's token endpoint.
func (f *oauthFlow) tokenContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, f.httpClient)
}

// tokensOf returns the parts of an OAuth token a session keeps.
func tokensOf(token *oauth2.Token) sessionTokens {
	return sessionTokens{
		AccessToken:  token.AccessToken,
		RefreshToken: token.RefreshToken,
		Expiry:       token.Expiry,
	}
}

// handleLogout ends the session the cookie names and clears the cookie.
func (f *oauthFlow) handleLogout(resp http.ResponseWriter, req *http.Request) {
	cookie, err := req.Cookie(f.cookieName(SessionCookie))
	if err == nil {
		destroyErr := f.endSession(req.Context(), cookie.Value)
		if destroyErr != nil {
			zap.L().Warn("failed to delete a session on logout", zap.Error(destroyErr))
		}
	}

	http.SetCookie(resp, f.cookie(SessionCookie, "", -1))
	resp.WriteHeader(http.StatusNoContent)
}

// endSession deletes a session, drops its access token from the identity
// cache and revokes its tokens on GitLab.
func (f *oauthFlow) endSession(ctx context.Context, sessionID string) error {
	tokens, err := f.sessions.load(ctx, sessionID)
	if err == nil {
		if cache, ok := f.verifier.(identityForgetter); ok {
			cache.forget(tokens.AccessToken)
		}

		f.revoke(ctx, tokens)
	}

	return f.sessions.destroy(ctx, sessionID)
}

// revoke asks GitLab to revoke a session's tokens (RFC 7009), preferring
// the refresh token, which revokes the whole grant. Failures are logged.
func (f *oauthFlow) revoke(ctx context.Context, tokens sessionTokens) {
	token, hint := tokens.RefreshToken, "refresh_token"
	if token == "" {
		token, hint = tokens.AccessToken, "access_token"
	}

	if token == "" {
		return
	}

	form := url.Values{"token": {token}, "token_type_hint": {hint}, "client_id": {f.config.ClientID}}
	if f.config.ClientSecret != "" {
		form.Set("client_secret", f.config.ClientSecret)
	}

	// Not cancelled with the request.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tokenEndpointTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.revokeURL, strings.NewReader(form.Encode()))
	if err != nil {
		zap.L().Warn("failed to build the gitlab token revocation", zap.Error(err))

		return
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := f.httpClient.Do(req)
	if err != nil {
		zap.L().Warn("failed to revoke an ended session's tokens on gitlab", zap.Error(err))

		return
	}

	defer closeBody(resp.Body)

	_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, maxRevokeResponse))
	if err != nil {
		zap.L().Debug("failed to read the gitlab token revocation response", zap.Error(err))
	}

	if resp.StatusCode != http.StatusOK {
		zap.L().Warn("gitlab refused to revoke an ended session's tokens", zap.Int("status", resp.StatusCode))
	}
}

// closeBody closes a response body, logging a failure.
func closeBody(body io.Closer) {
	err := body.Close()
	if err != nil {
		zap.L().Debug("failed to close a response body", zap.Error(err))
	}
}
