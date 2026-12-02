package cmd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/api"
	"github.com/boxboxjason/gitlab-achievements/internal/config"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/frontend"
	"github.com/boxboxjason/gitlab-achievements/web"
)

func TestNewHTTPServer_BoundsEveryPhaseOfAConnection(t *testing.T) {
	t.Parallel()

	conn, err := db.Open("sqlite://:memory:")
	if err != nil {
		t.Fatalf("failed to open database: %v", err)
	}

	sqlDB, err := conn.DB()
	if err != nil {
		t.Fatalf("failed to access the underlying connection: %v", err)
	}

	closeOnCleanup(t, sqlDB)

	cfg := &config.Config{ListenAddr: ":0"}
	srv := newHTTPServer(cfg, nil, nil, http.NotFoundHandler(), mustAPI(t, conn), nil)

	for name, timeout := range map[string]time.Duration{
		"ReadHeaderTimeout": srv.ReadHeaderTimeout,
		"ReadTimeout":       srv.ReadTimeout,
		"WriteTimeout":      srv.WriteTimeout,
		"IdleTimeout":       srv.IdleTimeout,
	} {
		if timeout <= 0 {
			t.Errorf("expected %s to be set, got %v", name, timeout)
		}
	}
}

func mustAPI(t *testing.T, conn *gorm.DB) *api.API {
	t.Helper()

	readAPI, err := api.New(conn, &api.Options{})
	if err != nil {
		t.Fatalf("failed to build api: %v", err)
	}

	return readAPI
}

// The binary serves the frontend compiled into it when one was built, and the
// API alone otherwise: a Go-only checkout embeds just the placeholder.
func TestBuildFrontend_ServesTheBuiltInOneUnderItsPolicy(t *testing.T) {
	t.Parallel()

	site, err := buildFrontend(&config.Config{GitLabURL: "http://gitlab.internal:8080"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !frontend.HasIndex(web.Dist()) {
		if site != nil {
			t.Fatal("expected no frontend from a binary built without one")
		}

		t.Skip("web/dist holds no build; run make web/build to cover the built-in frontend")
	}

	rec := httptest.NewRecorder()
	site.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/users/alice", http.NoBody))

	if rec.Code != http.StatusOK {
		t.Fatalf("expected the index for a client-side route, got %d", rec.Code)
	}

	policy := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(policy, "default-src 'self'") || !strings.Contains(policy, "http://gitlab.internal:8080") {
		t.Errorf("expected the built-in policy, admitting avatars from the instance, got %q", policy)
	}
}

// A login with no return_to lands on the frontend that is actually served,
// and on the API's record only when there is none.
func TestLoginLanding_FollowsTheServedFrontend(t *testing.T) {
	t.Parallel()

	own := loginLanding(&config.Config{FrontendDir: t.TempDir()})
	if own == nil || own("alice") != "/" {
		t.Fatal("expected an operator's frontend to be landed on at its root")
	}

	builtin := loginLanding(&config.Config{})

	if !frontend.HasIndex(web.Dist()) {
		if builtin != nil {
			t.Fatal("expected a binary without a frontend to land on the api")
		}

		t.Skip("web/dist holds no build; run make web/build to cover the built-in frontend")
	}

	if builtin == nil || builtin("a b") != "/users/a%20b" {
		t.Fatal("expected the built-in frontend's page for the user who logged in")
	}
}

// FRONTEND_DIR is served under the built-in frontend's policy unless the
// operator names another, or turns it off.
func TestFrontendDirPolicy(t *testing.T) {
	t.Parallel()

	gitlabURL := "https://gitlab.example.com"

	for csp, want := range map[string]string{
		"":                         builtinPolicy(gitlabURL),
		config.FrontendCSPDisabled: "",
		"default-src 'none'":       "default-src 'none'",
	} {
		if got := frontendDirPolicy(&config.Config{GitLabURL: gitlabURL, FrontendCSP: csp}); got != want {
			t.Errorf("FRONTEND_CSP=%q: got %q, want %q", csp, got, want)
		}
	}
}

func TestBuiltinPolicy_AdmitsAvatarsFromWhereGitLabKeepsThem(t *testing.T) {
	t.Parallel()

	policy := builtinPolicy("https://GitLab.example.com/some/path")

	if !strings.Contains(policy, "img-src 'self' data: https: https://gitlab.example.com;") {
		t.Errorf("expected the instance's origin among image sources, got %q", policy)
	}

	if !strings.Contains(policy, "frame-ancestors 'none'") || strings.Contains(policy, "unsafe") {
		t.Errorf("expected a strict policy, got %q", policy)
	}
}

func TestNewHTTPServer_FrontendNeverShadowsTheAPI(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("frontend"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	cfg := &config.Config{ListenAddr: ":0", FrontendDir: dir}

	site, err := buildFrontend(cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	conn, err := db.Open("sqlite://:memory:")
	if err != nil {
		t.Fatalf("failed to open database: %v", err)
	}

	srv := newHTTPServer(cfg, nil, nil, http.NotFoundHandler(), mustAPI(t, conn), site)

	for path, frontendExpected := range map[string]bool{
		"/":                   true,
		"/rankings":           true,
		"/healthz":            false,
		"/api/v1/leaderboard": false,
		"/oauth/login":        false,
		"/api/v1/nope":        false,
	} {
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody))

		if got := strings.Contains(rec.Body.String(), "frontend"); got != frontendExpected {
			t.Errorf("GET %s: served the frontend = %v, want %v (status %d)", path, got, frontendExpected, rec.Code)
		}
	}

	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/webhooks/gitlab", http.NoBody))

	if strings.Contains(rec.Body.String(), "frontend") {
		t.Error("expected webhook deliveries to reach the receiver, not the frontend")
	}
}
