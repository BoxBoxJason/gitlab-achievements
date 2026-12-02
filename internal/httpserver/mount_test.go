package httpserver_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/api"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/httpserver"
)

func doRequest(t *testing.T, s *httpserver.Server, method, path string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), method, path, http.NoBody)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)

	return rec
}

func TestMountWebhook_RoutesDeliveriesToTheHandler(t *testing.T) {
	t.Parallel()

	srv := httpserver.New(okCheck, okCheck, nil)

	var called bool

	srv.MountWebhook(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true

		w.WriteHeader(http.StatusOK)
	}))

	resp := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resp, httptest.NewRequestWithContext(t.Context(), http.MethodPost, httpserver.WebhookPath, http.NoBody))

	if !called {
		t.Error("expected the delivery to reach the mounted handler")
	}

	if resp.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", resp.Code)
	}
}

func TestMountWebhook_RejectsMethodsGitLabNeverUses(t *testing.T) {
	t.Parallel()

	srv := httpserver.New(okCheck, okCheck, nil)
	srv.MountWebhook(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("expected a GET not to reach the webhook handler")

		w.WriteHeader(http.StatusOK)
	}))

	resp := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resp, httptest.NewRequestWithContext(t.Context(), http.MethodGet, httpserver.WebhookPath, http.NoBody))

	if resp.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405 for a method GitLab never delivers with, got %d", resp.Code)
	}
}

func TestMountWebhook_StillRejectsOtherMethodsUnderACatchAll(t *testing.T) {
	t.Parallel()

	srv := httpserver.New(okCheck, okCheck, nil)
	srv.MountWebhook(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	srv.Mount("/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("expected the catch-all not to answer the webhook path")

		w.WriteHeader(http.StatusOK)
	}))

	resp := doRequest(t, srv, http.MethodGet, httpserver.WebhookPath)
	if resp.Code != http.StatusMethodNotAllowed || resp.Header().Get("Allow") != http.MethodPost {
		t.Errorf("expected 405 allowing POST, got %d (Allow: %q)", resp.Code, resp.Header().Get("Allow"))
	}

	if resp = doRequest(t, srv, http.MethodPost, httpserver.WebhookPath); resp.Code != http.StatusOK {
		t.Errorf("expected deliveries still to reach the webhook handler, got %d", resp.Code)
	}
}

func TestHandler_WebhookPathIsNotServedWhenNothingIsMounted(t *testing.T) {
	t.Parallel()

	srv := httpserver.New(okCheck, okCheck, nil)

	resp := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resp, httptest.NewRequestWithContext(t.Context(), http.MethodPost, httpserver.WebhookPath, http.NoBody))

	if resp.Code != http.StatusNotFound {
		t.Errorf("expected 404 with no receiver mounted, got %d", resp.Code)
	}
}

func TestMount_ServesASubtreeThroughItsOwnHandler(t *testing.T) {
	t.Parallel()

	srv := httpserver.New(okCheck, okCheck, nil)

	sub := http.NewServeMux()
	sub.HandleFunc("GET /api/v1/things/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)

		if _, err := fmt.Fprint(w, r.PathValue("id")); err != nil {
			t.Error(err)
		}
	})

	srv.Mount("/api/v1/", sub)

	rec := doRequest(t, srv, http.MethodGet, "/api/v1/things/42")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	// The prefix isn't stripped, so the mounted handler's own patterns
	// match the full path and its wildcards still resolve.
	if rec.Body.String() != "42" {
		t.Errorf("expected the path wildcard to reach the mounted handler, got %q", rec.Body.String())
	}
}

func TestMount_LeavesTheHealthEndpointsAlone(t *testing.T) {
	t.Parallel()

	srv := httpserver.New(okCheck, okCheck, nil)
	srv.Mount("/api/v1/", http.NotFoundHandler())

	if rec := doRequest(t, srv, http.MethodGet, "/healthz"); rec.Code != http.StatusOK {
		t.Errorf("expected /healthz to still answer, got %d", rec.Code)
	}
}

// TestMount_ReachesTheReadAPIThroughItsOwnPrefixes routes requests through
// the real API mounted at its own prefixes.
func TestMount_ReachesTheReadAPIThroughItsOwnPrefixes(t *testing.T) {
	t.Parallel()

	conn, err := db.Open("sqlite://:memory:")
	if err != nil {
		t.Fatalf("failed to open in-memory test database: %v", err)
	}

	if err = db.Migrate(conn); err != nil {
		t.Fatalf("failed to migrate test database: %v", err)
	}

	if err = conn.Create(&db.User{GitLabUserID: 42, Username: "alice", ExpTotal: 1350}).Error; err != nil {
		t.Fatalf("failed to seed a user: %v", err)
	}

	readAPI, err := api.New(conn, &api.Options{})
	if err != nil {
		t.Fatalf("failed to build the api: %v", err)
	}

	srv := httpserver.New(okCheck, okCheck, nil)
	srv.Mount(api.PathPrefix, readAPI.Handler())
	srv.Mount(api.OAuthPathPrefix, readAPI.Handler())

	rec := doRequest(t, srv, http.MethodGet, "/api/v1/users/alice/exp")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 through the mounted API, got %d (%s)", rec.Code, rec.Body.String())
	}

	if !strings.Contains(rec.Body.String(), `"exp_total":1350`) {
		t.Errorf("expected the EXP total in the body, got %q", rec.Body.String())
	}

	if rec = doRequest(t, srv, http.MethodGet, "/api/v1/leaderboard"); rec.Code != http.StatusOK {
		t.Errorf("expected the leaderboard to be reachable, got %d", rec.Code)
	}
}
