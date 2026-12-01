package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// stubVerifier stands in for GitLab during authentication tests.
type stubVerifier struct {
	identity *gitlabclient.Identity
	err      error
	calls    atomic.Int64
}

func (v *stubVerifier) Verify(context.Context, string) (*gitlabclient.Identity, error) {
	v.calls.Add(1)

	if v.err != nil {
		return nil, v.err
	}

	return v.identity, nil
}

// get issues a GET against an API and returns the recorder.
func get(t *testing.T, api *API, path string, decorate ...func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody)
	for _, d := range decorate {
		d(req)
	}

	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, req)

	return rec
}

// decode unmarshals a response body, failing the test if it isn't JSON.
func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()

	var payload T
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("failed to decode response %q: %v", rec.Body.String(), err)
	}

	return payload
}

// openAPI builds an unauthenticated API over conn.
func openAPI(conn *gorm.DB) *API {
	return mustNew(conn, &Options{})
}

func TestHandleUserEXP_ServesTheTotal(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 1350)

	rec := get(t, openAPI(conn), "/api/v1/users/alice/exp")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	got := decode[Summary](t, rec)
	if got.ExpTotal != 1350 || got.GitLabUserID != 42 || got.Username != "alice" {
		t.Errorf("unexpected payload: %+v", got)
	}
}

func TestHandleUser_ServesTheWholeRecord(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	userID := seedUser(t, conn, 42, "alice", 300)
	seedCounter(t, conn, userID, "commits", 412)
	seedAward(t, conn, userID, 3, 100, 300, appdb.AwardStatusAccepted)

	rec := get(t, openAPI(conn), "/api/v1/users/42")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	got := decode[Detail](t, rec)
	if got.ExpTotal != 300 || len(got.Counters) != 1 || len(got.Awards) != 1 {
		t.Errorf("unexpected payload: %+v", got)
	}
}

// The 404 and the zero total mean different things, and a caller has to be
// able to tell which it got.
func TestHandleUser_DistinguishesUnknownFromZero(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "known", 0)

	api := openAPI(conn)

	if rec := get(t, api, "/api/v1/users/known/exp"); rec.Code != http.StatusOK {
		t.Errorf("expected 200 for a known user with no EXP, got %d", rec.Code)
	}

	if rec := get(t, api, "/api/v1/users/stranger/exp"); rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 for a user never seen, got %d", rec.Code)
	}
}

func TestHandleLeaderboard_DefaultsAndValidatesTheLimit(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 1, "alice", 10)

	api := openAPI(conn)

	rec := get(t, api, "/api/v1/leaderboard")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	if got := decode[Leaderboard](t, rec); got.Limit != defaultLeaderboardLimit {
		t.Errorf("expected the default limit, got %d", got.Limit)
	}

	for _, bad := range []string{"0", "-1", "abc", "101"} {
		if rec = get(t, api, "/api/v1/leaderboard?limit="+bad); rec.Code != http.StatusBadRequest {
			t.Errorf("expected 400 for limit=%q, got %d", bad, rec.Code)
		}
	}
}

func TestErrorResponses_AreJSON(t *testing.T) {
	t.Parallel()

	rec := get(t, openAPI(testConn(t)), "/api/v1/users/nobody/exp")

	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("expected a JSON content type, got %q", ct)
	}

	if got := decode[errorBody](t, rec); got.Error == "" {
		t.Error("expected an error message in the body")
	}
}

// mustNew builds an API for a test. Construction fails only if the system
// random source does, which would fail every test anyway.
func mustNew(conn *gorm.DB, opts *Options) *API {
	api, err := New(conn, opts)
	if err != nil {
		panic(err)
	}

	return api
}
