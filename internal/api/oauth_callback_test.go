package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

func TestCallback_RejectsAStateMismatch(t *testing.T) {
	t.Parallel()

	api := testOAuthAPI(t, testConn(t), &stubVerifier{identity: &gitlabclient.Identity{ID: 1}})

	rec := get(t, api, CallbackPath+"?code=abc&state=attacker", func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: stateCookie, Value: "the-real-one"})
		req.AddCookie(&http.Cookie{Name: verifierCookie, Value: "verifier"})
	})

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for a mismatched state, got %d", rec.Code)
	}
}

func TestCallback_RejectsACallbackWithNoFlowInProgress(t *testing.T) {
	t.Parallel()

	api := testOAuthAPI(t, testConn(t), &stubVerifier{identity: &gitlabclient.Identity{ID: 1}})

	rec := get(t, api, CallbackPath+"?code=abc&state=whatever")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 with no state cookie, got %d", rec.Code)
	}
}

func TestCallback_RejectsACallbackCarryingNoCode(t *testing.T) {
	t.Parallel()

	api := testOAuthAPI(t, testConn(t), &stubVerifier{identity: &gitlabclient.Identity{ID: 1}})

	rec := get(t, api, CallbackPath+"?state=nonce", func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: stateCookie, Value: "nonce"})
		req.AddCookie(&http.Cookie{Name: verifierCookie, Value: "verifier"})
	})

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 with no authorization code, got %d", rec.Code)
	}
}

// GitLab reports a refusal in the query string alongside a 200, so it has
// to be checked before anything else in the callback is trusted.
func TestCallback_ReportsGitLabsRefusal(t *testing.T) {
	t.Parallel()

	api := testOAuthAPI(t, testConn(t), &stubVerifier{identity: &gitlabclient.Identity{ID: 1}})

	rec := get(t, api, CallbackPath+"?error=access_denied")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 when GitLab refuses the login, got %d", rec.Code)
	}
}

// A failed attempt must not leave a verifier behind that could be paired
// with a later code.
func TestCallback_ClearsFlowCookiesOnFailure(t *testing.T) {
	t.Parallel()

	api := testOAuthAPI(t, testConn(t), &stubVerifier{identity: &gitlabclient.Identity{ID: 1}})

	rec := get(t, api, CallbackPath+"?code=abc&state=wrong", func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: stateCookie, Value: "right"})
		req.AddCookie(&http.Cookie{Name: verifierCookie, Value: "verifier"})
	})

	cleared := map[string]bool{}

	for _, cookie := range rec.Result().Cookies() {
		if cookie.MaxAge < 0 {
			cleared[cookie.Name] = true
		}
	}

	for _, name := range []string{stateCookie, verifierCookie} {
		if !cleared[name] {
			t.Errorf("expected %s to be cleared after a failed callback", name)
		}
	}
}

func TestLogout_ClearsTheSessionAndItsCookie(t *testing.T) {
	t.Parallel()

	api := flowAPI(t, fakeGitLab(t, grantRefresh).URL, &stubVerifier{identity: &gitlabclient.Identity{ID: 1}})

	id, _, err := api.sessions.create(t.Context(), sessionTokens{AccessToken: "token", Expiry: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatalf("failed to create a session: %v", err)
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, LogoutPath, http.NoBody)
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: id})

	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rec.Code)
	}

	if _, err = api.sessions.loadToken(t.Context(), id); !errors.Is(err, errNoSession) {
		t.Errorf("expected the session to be gone, got: %v", err)
	}

	var cleared bool

	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == SessionCookie && cookie.MaxAge < 0 {
			cleared = true
		}
	}

	if !cleared {
		t.Error("expected the session cookie to be cleared")
	}
}

// Logging out changes state, so it must not be reachable by a link or a
// prefetch.
func TestLogout_RejectsAGET(t *testing.T) {
	t.Parallel()

	api := testOAuthAPI(t, testConn(t), &stubVerifier{identity: &gitlabclient.Identity{ID: 1}})

	if rec := get(t, api, LogoutPath); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405 for a GET logout, got %d", rec.Code)
	}
}
