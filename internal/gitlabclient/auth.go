package gitlabclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
)

// ErrInvalidToken reports that GitLab rejected the presented credential:
// it is missing, malformed, expired, revoked, or lacks the scope to read
// the identity behind it.
var ErrInvalidToken = errors.New("gitlab rejected the token")

// verifyTimeout bounds a single identity lookup.
const verifyTimeout = 10 * time.Second

// Identity is who a token belongs to on the GitLab instance.
type Identity struct {
	Username  string `json:"username"`
	AvatarURL string `json:"avatar_url"`
	ID        int64  `json:"id"`
	IsAdmin   bool   `json:"is_admin"`
}

// TokenVerifier resolves callers' GitLab credentials to the identity behind
// them.
//
// It accepts personal access tokens, and OAuth access tokens issued by the
// configured application, which is checked through /oauth/token/info.
type TokenVerifier struct {
	http     *http.Client
	baseURL  string
	clientID string
}

// NewTokenVerifier builds a TokenVerifier for the instance at baseURL,
// accepting OAuth access tokens only when issued by the application
// clientID.
func NewTokenVerifier(baseURL, clientID string) (*TokenVerifier, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		return nil, errors.New("failed to build gitlab token verifier: base URL is empty")
	}

	// Without a client ID every OAuth token would be some other
	// application's; refusing to build is clearer than refusing them all.
	if strings.TrimSpace(clientID) == "" {
		return nil, errors.New("failed to build gitlab token verifier: oauth client ID is empty")
	}

	return &TokenVerifier{
		baseURL:  trimmed,
		clientID: clientID,
		http: &http.Client{
			Timeout:   verifyTimeout,
			Transport: metrics.Transport("verify", http.DefaultTransport),
		},
	}, nil
}

// Verify resolves token to the identity GitLab says it belongs to. Results
// are not cached.
func (v *TokenVerifier) Verify(ctx context.Context, token string) (*Identity, error) {
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("%w: no credential presented", ErrInvalidToken)
	}

	err := v.checkApplication(ctx, token)
	if err != nil {
		return nil, err
	}

	resp, err := v.get(ctx, "/api/v4/user", token)
	if err != nil {
		return nil, fmt.Errorf("failed to verify token against gitlab: %w", err)
	}

	defer resp.Body.Close() //nolint:errcheck // nothing actionable on a response body close

	return decodeIdentity(resp)
}

// checkApplication refuses an OAuth access token issued to another
// application. Tokens the token info endpoint does not know (personal access
// tokens, expired tokens) pass through.
func (v *TokenVerifier) checkApplication(ctx context.Context, token string) error {
	resp, err := v.get(ctx, "/oauth/token/info", token)
	if err != nil {
		return fmt.Errorf("failed to look up the token's oauth application on gitlab: %w", err)
	}

	defer resp.Body.Close() //nolint:errcheck // nothing actionable on a response body close

	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("gitlab returned status %d looking up a token's oauth application", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxIdentityBytes))
	if err != nil {
		return fmt.Errorf("failed to read gitlab token info response: %w", err)
	}

	var info tokenInfo

	err = json.Unmarshal(body, &info)
	if err != nil {
		return fmt.Errorf("failed to decode gitlab token info response: %w", err)
	}

	if info.Application.UID != v.clientID {
		return fmt.Errorf("%w: it was issued to another oauth application", ErrInvalidToken)
	}

	return nil
}

// tokenInfo is the part of GitLab's /oauth/token/info response this package
// reads.
type tokenInfo struct {
	Application tokenApplication `json:"application"`
}

// tokenApplication is the application an OAuth token was issued to.
type tokenApplication struct {
	UID string `json:"uid"`
}

// get sends an authenticated GET for path with token as the bearer.
func (v *TokenVerifier) get(ctx context.Context, path, token string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.baseURL+path, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("failed to build gitlab request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := v.http.Do(req)
	if err != nil {
		return nil, err //nolint:wrapcheck // callers say which lookup failed
	}

	return resp, nil
}

// decodeIdentity turns GitLab's answer into an Identity, mapping a refusal
// to ErrInvalidToken and everything else to a plain error.
func decodeIdentity(resp *http.Response) (*Identity, error) {
	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("%w (status %d)", ErrInvalidToken, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("gitlab returned status %d verifying a token", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxIdentityBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to read gitlab identity response: %w", err)
	}

	var identity Identity

	err = json.Unmarshal(body, &identity)
	if err != nil {
		return nil, fmt.Errorf("failed to decode gitlab identity response: %w", err)
	}

	// A 200 carrying no user ID is not an identity, whatever else it is;
	// treating it as one would authenticate a caller as user zero.
	if identity.ID == 0 {
		return nil, fmt.Errorf("%w: gitlab returned no user for it", ErrInvalidToken)
	}

	return &identity, nil
}

// maxIdentityBytes bounds how much of GitLab's identity response is read.
const maxIdentityBytes = 1 << 20 // 1 MiB
