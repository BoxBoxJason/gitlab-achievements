package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// testOAuthAPI builds an API with the login flow wired up.
func testOAuthAPI(t *testing.T, conn *gorm.DB, verifier Verifier) *API {
	t.Helper()

	return mustNew(conn, &Options{
		Verifier: verifier,
		OAuth: &OAuthOptions{
			GitLabURL: "https://gitlab.example.com",
			PublicURL: "https://achievements.example.com",
			ClientID:  "client-id",
		},
	})
}

func TestLogin_RedirectsToGitLabWithPKCEAndState(t *testing.T) {
	t.Parallel()

	api := testOAuthAPI(t, testConn(t), &stubVerifier{identity: &gitlabclient.Identity{ID: 1}})

	rec := get(t, api, LoginPath)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected a redirect, got %d", rec.Code)
	}

	target, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("failed to parse the redirect: %v", err)
	}

	if target.Host != "gitlab.example.com" || target.Path != "/oauth/authorize" {
		t.Errorf("expected a redirect to GitLab's authorize endpoint, got %q", target)
	}

	query := target.Query()
	if query.Get("code_challenge") == "" || query.Get("code_challenge_method") != "S256" {
		t.Errorf("expected an S256 PKCE challenge, got %v", query)
	}

	if query.Get("state") == "" {
		t.Error("expected a state nonce")
	}

	if query.Get("redirect_uri") != "https://achievements.example.com"+CallbackPath {
		t.Errorf("unexpected redirect_uri %q", query.Get("redirect_uri"))
	}

	if query.Get("scope") != "read_user" {
		t.Errorf("expected to request read_user only, got %q", query.Get("scope"))
	}
}

// The state nonce and the PKCE verifier are what tie the callback to the
// browser that started the flow, and neither is any use to a script.
func TestLogin_StashesFlowStateInHttpOnlyCookies(t *testing.T) {
	t.Parallel()

	api := testOAuthAPI(t, testConn(t), &stubVerifier{identity: &gitlabclient.Identity{ID: 1}})

	rec := get(t, api, LoginPath)

	found := map[string]*http.Cookie{}
	for _, cookie := range rec.Result().Cookies() {
		found[cookie.Name] = cookie
	}

	for _, name := range []string{stateCookie, verifierCookie} {
		cookie, ok := found[name]
		if !ok {
			t.Fatalf("expected a %s cookie", name)
		}

		if !cookie.HttpOnly {
			t.Errorf("expected %s to be HttpOnly", name)
		}

		if !cookie.Secure {
			t.Errorf("expected %s to be Secure behind an https public URL", name)
		}
	}
}

// A Secure cookie is never sent back over plain http, so marking one on an
// http deployment would leave the flow unable to ever complete.
func TestLogin_DoesNotMarkCookiesSecureOnAPlainHTTPDeployment(t *testing.T) {
	t.Parallel()

	api := mustNew(testConn(t), &Options{
		Verifier: &stubVerifier{identity: &gitlabclient.Identity{ID: 1}},
		OAuth: &OAuthOptions{
			GitLabURL: "http://gitlab.internal",
			PublicURL: "http://achievements.internal",
			ClientID:  "client-id",
		},
	})

	rec := get(t, api, LoginPath)
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Secure {
			t.Errorf("expected %s not to be Secure on an http deployment", cookie.Name)
		}

		// A browser refuses a __Host- cookie that isn't Secure.
		if strings.HasPrefix(cookie.Name, hostPrefix) {
			t.Errorf("expected %s to drop the __Host- prefix on an http deployment", cookie.Name)
		}
	}
}

// Behind https, every cookie is bound to this app's exact origin, so a
// sibling subdomain cannot plant one of the same name for it to read.
func TestLogin_BindsCookiesToTheOriginBehindHTTPS(t *testing.T) {
	t.Parallel()

	api := testOAuthAPI(t, testConn(t), &stubVerifier{identity: &gitlabclient.Identity{ID: 1}})

	rec := get(t, api, LoginPath)

	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("expected the login to set cookies")
	}

	for _, cookie := range cookies {
		if !strings.HasPrefix(cookie.Name, hostPrefix) || cookie.Path != "/" || cookie.Domain != "" || !cookie.Secure {
			t.Errorf("expected %s to meet the __Host- rules, got path=%q domain=%q secure=%v",
				cookie.Name, cookie.Path, cookie.Domain, cookie.Secure)
		}
	}
}

// The login routes are how a browser acquires a credential, so requiring
// one to reach them would be a deadlock.
func TestOAuthRoutes_AreNotBehindAuthentication(t *testing.T) {
	t.Parallel()

	api := testOAuthAPI(t, testConn(t), &stubVerifier{err: gitlabclient.ErrInvalidToken})

	if rec := get(t, api, LoginPath); rec.Code != http.StatusFound {
		t.Errorf("expected login to be reachable without a credential, got %d", rec.Code)
	}
}

// Without OAuth configured there is no login flow, and the routes should
// simply not be there rather than half-answer.
func TestOAuthRoutes_AbsentWhenNotConfigured(t *testing.T) {
	t.Parallel()

	api := mustNew(testConn(t), &Options{Verifier: &stubVerifier{identity: &gitlabclient.Identity{ID: 1}}})

	if rec := get(t, api, LoginPath); rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 with no OAuth configured, got %d", rec.Code)
	}
}

func TestNewOAuthFlow_BuildsGitLabEndpointsFromTheBaseURL(t *testing.T) {
	t.Parallel()

	flow := newOAuthFlow(&OAuthOptions{
		GitLabURL: "https://gitlab.example.com/",
		PublicURL: "https://achievements.example.com/",
		ClientID:  "id",
	}, testSessions(t), &stubVerifier{})

	if !strings.HasSuffix(flow.config.Endpoint.AuthURL, "/oauth/authorize") ||
		strings.Contains(flow.config.Endpoint.AuthURL, "//oauth") {
		t.Errorf("unexpected authorize URL %q", flow.config.Endpoint.AuthURL)
	}

	if flow.config.RedirectURL != "https://achievements.example.com"+CallbackPath {
		t.Errorf("unexpected redirect URL %q", flow.config.RedirectURL)
	}
}
