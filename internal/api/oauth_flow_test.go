package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// refreshAnswer is how a fake GitLab answers refresh token grants.
type refreshAnswer int

const (
	// grantRefresh issues new tokens.
	grantRefresh refreshAnswer = iota
	// refuseRefresh answers invalid_grant.
	refuseRefresh
)

// recordingGitLab is a fake GitLab and the forms posted to its revocation
// endpoint.
type recordingGitLab struct {
	server  *httptest.Server
	revoked func() []url.Values
}

// fakeGitLab answers GitLab's token endpoint for authorization codes and
// refresh tokens. Its revocation endpoint accepts everything.
func fakeGitLab(t *testing.T, refresh refreshAnswer) *httptest.Server {
	t.Helper()

	return revocationRecordingGitLab(t, refresh).server
}

// revocationRecordingGitLab is fakeGitLab, also reporting every form posted
// to its revocation endpoint.
func revocationRecordingGitLab(t *testing.T, refresh refreshAnswer) *recordingGitLab {
	t.Helper()

	var (
		mu      sync.Mutex
		revoked []url.Values
	)

	server := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if err := req.ParseForm(); err != nil {
			t.Error(err)
		}

		if req.URL.Path == "/oauth/revoke" {
			mu.Lock()
			revoked = append(revoked, req.PostForm)
			mu.Unlock()

			return
		}

		if req.URL.Path != "/oauth/token" {
			http.NotFound(resp, req)

			return
		}

		resp.Header().Set("Content-Type", "application/json")

		if req.Form.Get("grant_type") == "refresh_token" && refresh == refuseRefresh {
			resp.WriteHeader(http.StatusBadRequest)
			if _, err := resp.Write([]byte(`{"error":"invalid_grant","error_description":"revoked"}`)); err != nil {
				t.Error(err)
			}

			return
		}

		err := json.NewEncoder(resp).Encode(map[string]any{
			"access_token":  "access-for-" + req.Form.Get("grant_type"),
			"refresh_token": "refresh-" + req.Form.Get("grant_type"),
			"token_type":    "Bearer",
			"expires_in":    7200,
		})
		if err != nil {
			t.Error(err)
		}
	}))

	t.Cleanup(server.Close)

	return &recordingGitLab{server: server, revoked: func() []url.Values {
		mu.Lock()
		defer mu.Unlock()

		return append([]url.Values(nil), revoked...)
	}}
}

// rejectingGitLab answers every token request as GitLab does when the app's
// own OAuth client credentials are wrong.
func rejectingGitLab(t *testing.T) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.Header().Set("Content-Type", "application/json")
		resp.WriteHeader(http.StatusUnauthorized)
		if _, err := resp.Write([]byte(`{"error":"invalid_client","error_description":"Client authentication failed"}`)); err != nil {
			t.Error(err)
		}
	}))

	t.Cleanup(server.Close)

	return server
}

func flowAPI(t *testing.T, gitlabURL string, verifier Verifier) *API {
	t.Helper()

	return mustNew(testConn(t), &Options{
		Verifier: verifier,
		OAuth: &OAuthOptions{
			GitLabURL:     gitlabURL,
			PublicURL:     "https://achievements.example.com",
			ClientID:      "client-id",
			ReturnOrigins: []string{"https://rankings.example.com"},
		},
	})
}

// login runs the whole flow and returns the callback's response.
func login(t *testing.T, api *API, returnTo string) *httptest.ResponseRecorder {
	t.Helper()

	path := LoginPath
	if returnTo != "" {
		path += "?return_to=" + url.QueryEscape(returnTo)
	}

	start := get(t, api, path)
	if start.Code != http.StatusFound {
		t.Fatalf("expected the login to redirect to GitLab, got %d (%s)", start.Code, start.Body.String())
	}

	authorize, err := url.Parse(start.Header().Get("Location"))
	if err != nil {
		t.Fatalf("failed to parse redirect: %v", err)
	}

	return get(t, api, CallbackPath+"?code=the-code&state="+url.QueryEscape(authorize.Query().Get("state")),
		func(req *http.Request) {
			for _, cookie := range start.Result().Cookies() {
				req.AddCookie(cookie)
			}
		})
}

func TestLogin_ReturnsToTheRequestedPage(t *testing.T) {
	t.Parallel()

	gitlab := fakeGitLab(t, grantRefresh)
	api := flowAPI(t, gitlab.URL, &stubVerifier{identity: &gitlabclient.Identity{ID: 42, Username: "alice"}})

	for returnTo, want := range map[string]string{
		"":                                "/api/v1/users/alice",
		"/rankings?tab=week#top":          "/rankings?tab=week#top",
		"https://rankings.example.com/me": "https://rankings.example.com/me",
		"https://achievements.example.com/boards": "https://achievements.example.com/boards",
	} {
		rec := login(t, api, returnTo)
		if rec.Code != http.StatusFound {
			t.Fatalf("return_to %q: expected a redirect, got %d (%s)", returnTo, rec.Code, rec.Body.String())
		}

		if got := rec.Header().Get("Location"); got != want {
			t.Errorf("return_to %q: landed on %q, want %q", returnTo, got, want)
		}
	}
}

func TestLogin_WithoutReturnToLandsWhereConfigured(t *testing.T) {
	t.Parallel()

	gitlab := fakeGitLab(t, grantRefresh)
	api := mustNew(testConn(t), &Options{
		Verifier: &stubVerifier{identity: &gitlabclient.Identity{ID: 42, Username: "alice"}},
		OAuth: &OAuthOptions{
			GitLabURL: gitlab.URL,
			PublicURL: "https://achievements.example.com",
			ClientID:  "client-id",
			Landing:   func(username string) string { return "/users/" + username },
		},
	})

	for returnTo, want := range map[string]string{
		"":        "/users/alice",
		"/boards": "/boards",
	} {
		rec := login(t, api, returnTo)
		if got := rec.Header().Get("Location"); rec.Code != http.StatusFound || got != want {
			t.Errorf("return_to %q: got %d to %q, want a redirect to %q", returnTo, rec.Code, got, want)
		}
	}
}

func TestLogin_WithoutReturnToDropsAnAbandonedLoginsDestination(t *testing.T) {
	t.Parallel()

	api := flowAPI(t, "https://gitlab.example.com", &stubVerifier{identity: &gitlabclient.Identity{ID: 1}})

	rec := get(t, api, LoginPath)

	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == returnCookie && cookie.MaxAge >= 0 {
			t.Fatalf("expected a login without return_to to expire any stashed destination, got %+v", cookie)
		}
	}
}
