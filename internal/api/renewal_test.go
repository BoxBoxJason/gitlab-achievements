package api

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// fakeRefresher stands in for GitLab's token endpoint.
type fakeRefresher struct {
	err   error
	calls atomic.Int32
	delay time.Duration
}

func (f *fakeRefresher) refresh(_ context.Context, refreshToken string) (sessionTokens, error) {
	f.calls.Add(1)
	time.Sleep(f.delay)

	if f.err != nil {
		return sessionTokens{}, f.err
	}

	return sessionTokens{
		AccessToken:  "renewed-from-" + refreshToken,
		RefreshToken: "rotated",
		Expiry:       time.Now().Add(2 * time.Hour),
	}, nil
}

// refreshFixture is an API with one session whose access token has expired.
type refreshFixture struct {
	api       *API
	sessionID string
}

func refreshingAPI(t *testing.T, refresher Refresher, verifier Verifier) refreshFixture {
	t.Helper()

	// A file rather than ":memory:", whose every pooled connection is a
	// separate empty database: the concurrency test needs several at once.
	conn, err := appdb.Open("sqlite://" + filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("failed to open database: %v", err)
	}

	if err = appdb.Migrate(conn); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	seedUser(t, conn, 42, "alice", 10)

	api := mustNew(conn, &Options{Verifier: verifier})
	api.auth.refresher = refresher

	id, _, err := api.sessions.create(t.Context(), sessionTokens{
		AccessToken:  "stale",
		RefreshToken: "original",
		Expiry:       time.Now().Add(-time.Minute),
	})
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	return refreshFixture{api: api, sessionID: id}
}

func withSession(id string) func(*http.Request) {
	return func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: id})
	}
}

func TestAuth_RenewsAnExpiredSessionTransparently(t *testing.T) {
	t.Parallel()

	refresher := &fakeRefresher{}
	verifier := &recordingVerifier{identity: &gitlabclient.Identity{ID: 1}}
	fixture := refreshingAPI(t, refresher, verifier)
	api, id := fixture.api, fixture.sessionID

	rec := get(t, api, "/api/v1/users/alice/exp", withSession(id))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on a renewed session, got %d (%s)", rec.Code, rec.Body.String())
	}

	if verifier.lastToken != "renewed-from-original" {
		t.Errorf("expected the renewed token to be verified, got %q", verifier.lastToken)
	}

	tokens, err := api.sessions.load(t.Context(), id)
	if err != nil || tokens.RefreshToken != "rotated" || tokens.expiresWithin(time.Hour) {
		t.Errorf("expected the rotated tokens to be stored, got %+v (%v)", tokens, err)
	}

	get(t, api, "/api/v1/users/alice/exp", withSession(id))

	if refresher.calls.Load() != 1 {
		t.Errorf("expected a fresh token not to be renewed again, got %d renewals", refresher.calls.Load())
	}
}

func TestAuth_RenewalSurvivesFailingToSaveIt(t *testing.T) {
	t.Parallel()

	refresher := &fakeRefresher{}
	verifier := &recordingVerifier{identity: &gitlabclient.Identity{ID: 1}}
	fixture := refreshingAPI(t, refresher, verifier)
	api, id := fixture.api, fixture.sessionID
	failing := failUpdates(t, api.sessions.conn)

	rec := get(t, api, "/api/v1/users/alice/exp", withSession(id))
	if rec.Code != http.StatusOK || verifier.lastToken != "renewed-from-original" {
		t.Fatalf("expected the renewed token to serve the request, got %d with %q", rec.Code, verifier.lastToken)
	}

	failing.Store(false)

	get(t, api, "/api/v1/users/alice/exp", withSession(id))

	if refresher.calls.Load() != 1 || verifier.lastToken != "renewed-from-original" {
		t.Errorf("expected the held token reused without spending the refresh token again, got %d renewals and %q",
			refresher.calls.Load(), verifier.lastToken)
	}
}

// GitLab's refresh tokens work once, so concurrent requests on an expiring
// session must share one renewal rather than race and spend it twice.
func TestAuth_ConcurrentRequestsShareOneRenewal(t *testing.T) {
	t.Parallel()

	refresher := &fakeRefresher{delay: 50 * time.Millisecond}
	fixture := refreshingAPI(t, refresher, &stubVerifier{identity: &gitlabclient.Identity{ID: 1}})
	api, id := fixture.api, fixture.sessionID

	var (
		wg    sync.WaitGroup
		codes sync.Map
	)

	for index := range 10 {
		wg.Go(func() {
			codes.Store(index, get(t, api, "/api/v1/users/alice/exp", withSession(id)).Code)
		})
	}

	wg.Wait()

	codes.Range(func(_, code any) bool {
		if code != http.StatusOK {
			t.Errorf("expected every concurrent request to succeed, got %v", code)
		}

		return true
	})

	if refresher.calls.Load() != 1 {
		t.Fatalf("expected one renewal for ten concurrent requests, got %d", refresher.calls.Load())
	}
}

func TestAuth_RefusedRenewalEndsTheSession(t *testing.T) {
	t.Parallel()

	refresher := &fakeRefresher{err: errRefreshRejected}
	fixture := refreshingAPI(t, refresher, &stubVerifier{identity: &gitlabclient.Identity{ID: 1}})
	api, id := fixture.api, fixture.sessionID

	if rec := get(t, api, "/api/v1/users/alice/exp", withSession(id)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 once GitLab refuses the refresh token, got %d", rec.Code)
	}

	if _, err := api.sessions.load(t.Context(), id); !errors.Is(err, errNoSession) {
		t.Errorf("expected the dead session to be deleted, got %v", err)
	}
}

func TestAuth_UnreachableTokenEndpointIs503(t *testing.T) {
	t.Parallel()

	refresher := &fakeRefresher{err: errors.New("connection refused")}
	fixture := refreshingAPI(t, refresher, &stubVerifier{identity: &gitlabclient.Identity{ID: 1}})
	api, id := fixture.api, fixture.sessionID

	if rec := get(t, api, "/api/v1/users/alice/exp", withSession(id)); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when GitLab cannot be asked, got %d", rec.Code)
	}

	if _, err := api.sessions.load(t.Context(), id); err != nil {
		t.Errorf("expected the session to survive a transient failure, got %v", err)
	}
}

// Renewal starts a minute early, so a token GitLab could not renew just now
// still works and is used rather than answered with 503.
func TestAuth_UnreachableTokenEndpointFallsBackToAStillValidToken(t *testing.T) {
	t.Parallel()

	refresher := &fakeRefresher{err: errors.New("connection refused")}
	verifier := &recordingVerifier{identity: &gitlabclient.Identity{ID: 1}}
	api := refreshingAPI(t, refresher, verifier).api

	id, _, err := api.sessions.create(t.Context(), sessionTokens{
		AccessToken:  "nearly-expired",
		RefreshToken: "original",
		Expiry:       time.Now().Add(30 * time.Second),
	})
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	if rec := get(t, api, "/api/v1/users/alice/exp", withSession(id)); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on a still-valid token, got %d (%s)", rec.Code, rec.Body.String())
	}

	if verifier.lastToken != "nearly-expired" {
		t.Errorf("expected the current token to be used, got %q", verifier.lastToken)
	}
}
