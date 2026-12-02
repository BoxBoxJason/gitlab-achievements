package gitlabclient_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// oauthServer stands in for a GitLab instance answering /oauth/token/info
// with tokenInfo and everything else with handler.
func oauthServer(t *testing.T, tokenInfo, handler http.HandlerFunc) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/token/info" {
			tokenInfo(w, r)

			return
		}

		handler(w, r)
	}))
	t.Cleanup(srv.Close)

	return srv
}

// issuedTo answers token info for an OAuth token application uid issued.
func issuedTo(t *testing.T, uid string) http.HandlerFunc {
	t.Helper()

	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`{"resource_owner_id": 42, "scope": ["read_user"], "application": {"uid": "` + uid + `"}}`)); err != nil {
			t.Error(err)
		}
	}
}

func TestVerify_AcceptsAnOAuthTokenThisAppIssued(t *testing.T) {
	t.Parallel()

	srv := oauthServer(t, issuedTo(t, clientID), func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write([]byte(`{"id": 42, "username": "alice"}`)); err != nil {
			t.Error(err)
		}
	})

	verifier, err := gitlabclient.NewTokenVerifier(srv.URL, clientID)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	identity, err := verifier.Verify(t.Context(), "our-oauth-token")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if identity.ID != 42 {
		t.Errorf("unexpected identity: %+v", identity)
	}
}

func TestVerify_RefusesAnOAuthTokenAnotherApplicationIssued(t *testing.T) {
	t.Parallel()

	var identityAsked bool

	srv := oauthServer(t, issuedTo(t, "other-app-uid"), func(w http.ResponseWriter, _ *http.Request) {
		identityAsked = true

		if _, err := w.Write([]byte(`{"id": 42, "username": "alice"}`)); err != nil {
			t.Error(err)
		}
	})

	verifier, err := gitlabclient.NewTokenVerifier(srv.URL, clientID)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	_, err = verifier.Verify(t.Context(), "other-app-oauth-token")
	if !errors.Is(err, gitlabclient.ErrInvalidToken) {
		t.Errorf("expected another application's token to be refused, got: %v", err)
	}

	if identityAsked {
		t.Error("expected the identity not to be looked up for a refused token")
	}
}

// Not knowing which application issued a token is not a verdict on it, so
// a token info outage must not read as a bad token either.
func TestVerify_DoesNotReportATokenInfoOutageAsARefusal(t *testing.T) {
	t.Parallel()

	srv := oauthServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}, func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write([]byte(`{"id": 42}`)); err != nil {
			t.Error(err)
		}
	})

	verifier, err := gitlabclient.NewTokenVerifier(srv.URL, clientID)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	_, err = verifier.Verify(t.Context(), "token")
	if err == nil {
		t.Fatal("expected an error")
	}

	if errors.Is(err, gitlabclient.ErrInvalidToken) {
		t.Errorf("expected a token info outage not to look like a bad token, got: %v", err)
	}
}
