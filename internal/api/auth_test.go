package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// With no verifier configured the API is open, which is the default
// posture and has to stay that way for an existing deployment.
func TestAuth_OpenWhenNoVerifierIsConfigured(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 10)

	if rec := get(t, openAPI(conn), "/api/v1/users/alice/exp"); rec.Code != http.StatusOK {
		t.Errorf("expected 200 without a credential, got %d", rec.Code)
	}
}

func authenticatedAPI(t *testing.T, conn *gorm.DB, verifier Verifier) *API {
	t.Helper()

	return mustNew(conn, &Options{Verifier: verifier})
}

func TestAuth_RejectsARequestWithNoCredential(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 10)

	verifier := &stubVerifier{identity: &gitlabclient.Identity{ID: 1, Username: "caller"}}

	rec := get(t, authenticatedAPI(t, conn, verifier), "/api/v1/users/alice/exp")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 without a credential, got %d", rec.Code)
	}

	if verifier.calls.Load() != 0 {
		t.Errorf("expected GitLab not to be consulted without a credential, got %d calls", verifier.calls.Load())
	}
}

func TestAuth_AcceptsABearerToken(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 10)

	verifier := &stubVerifier{identity: &gitlabclient.Identity{ID: 1, Username: "caller"}}

	rec := get(t, authenticatedAPI(t, conn, verifier), "/api/v1/users/alice/exp", func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer glpat-something")
	})

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200 with a valid token, got %d (%s)", rec.Code, rec.Body.String())
	}
}

// Any authenticated GitLab identity may read anybody's record: the thing
// being prevented is anonymous enumeration, not user-to-user reads.
func TestAuth_AnyIdentityMayReadAnyUser(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 10)

	verifier := &stubVerifier{identity: &gitlabclient.Identity{ID: 999, Username: "somebody-else"}}

	rec := get(t, authenticatedAPI(t, conn, verifier), "/api/v1/users/alice", func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer token")
	})

	if rec.Code != http.StatusOK {
		t.Errorf("expected any authenticated caller to read any user, got %d", rec.Code)
	}
}

func TestAuth_RejectsAMalformedAuthorizationHeader(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	verifier := &stubVerifier{identity: &gitlabclient.Identity{ID: 1}}

	for _, header := range []string{"token-without-scheme", "Bearer ", "Basic abc"} {
		rec := get(t, authenticatedAPI(t, conn, verifier), "/api/v1/users/alice/exp", func(req *http.Request) {
			req.Header.Set("Authorization", header)
		})

		if rec.Code != http.StatusUnauthorized {
			t.Errorf("expected 401 for header %q, got %d", header, rec.Code)
		}
	}
}

// A token GitLab refuses is the caller's problem: 401, and they should go
// and fix their token.
func TestAuth_RejectedTokenIs401(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	verifier := &stubVerifier{err: gitlabclient.ErrInvalidToken}

	rec := get(t, authenticatedAPI(t, conn, verifier), "/api/v1/users/alice/exp", func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer stale")
	})

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for a token GitLab rejected, got %d", rec.Code)
	}
}

// A token that could not be checked at all is this app's problem: 503, not
// 401, so nobody is told to rotate a credential that is perfectly good.
func TestAuth_UnreachableGitLabIs503(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	verifier := &stubVerifier{err: errors.New("dial tcp: connection refused")}

	rec := get(t, authenticatedAPI(t, conn, verifier), "/api/v1/users/alice/exp", func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer fine")
	})

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503 when GitLab cannot be reached, got %d", rec.Code)
	}
}

// GitLab's own error can name internal hosts, and the caller can do
// nothing with it.
func TestAuth_DoesNotLeakGitLabsErrorToTheCaller(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	verifier := &stubVerifier{err: errors.New("dial tcp 10.0.0.5:443: connection refused")}

	rec := get(t, authenticatedAPI(t, conn, verifier), "/api/v1/users/alice/exp", func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer fine")
	})

	if body := rec.Body.String(); strings.Contains(body, "10.0.0.5") {
		t.Errorf("expected the upstream error to stay out of the body, got %q", body)
	}
}

func TestAuth_AcceptsASessionCookie(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 10)

	verifier := &stubVerifier{identity: &gitlabclient.Identity{ID: 1, Username: "caller"}}
	api := authenticatedAPI(t, conn, verifier)

	id, _, err := api.sessions.create(t.Context(), sessionTokens{AccessToken: "gitlab-access-token", Expiry: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatalf("failed to create a session: %v", err)
	}

	rec := get(t, api, "/api/v1/users/alice/exp", func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: id})
	})

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200 with a session cookie, got %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestAuth_RejectsAnUnknownSessionCookie(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	verifier := &stubVerifier{identity: &gitlabclient.Identity{ID: 1}}

	rec := get(t, authenticatedAPI(t, conn, verifier), "/api/v1/users/alice/exp", func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: "not-a-session"})
	})

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for an unknown session, got %d", rec.Code)
	}
}

// An explicit Authorization header must win, so a caller who sends one is
// never silently authenticated as whoever the browser is logged in as.
func TestAuth_PrefersTheHeaderOverTheCookie(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 10)

	verifier := &recordingVerifier{identity: &gitlabclient.Identity{ID: 1}}
	api := authenticatedAPI(t, conn, verifier)

	id, _, err := api.sessions.create(t.Context(), sessionTokens{AccessToken: "session-token", Expiry: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatalf("failed to create a session: %v", err)
	}

	get(t, api, "/api/v1/users/alice/exp", func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer header-token")
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: id})
	})

	if verifier.lastToken != "header-token" {
		t.Errorf("expected the header's token to be used, got %q", verifier.lastToken)
	}
}

// recordingVerifier remembers which credential it was handed.
type recordingVerifier struct {
	identity  *gitlabclient.Identity
	lastToken string
}

func (v *recordingVerifier) Verify(_ context.Context, token string) (*gitlabclient.Identity, error) {
	v.lastToken = token

	return v.identity, nil
}
