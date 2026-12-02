package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/exclusion"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

func groupAPI(t *testing.T, identity *gitlabclient.Identity, isMember MembershipChecker) *API {
	t.Helper()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 10)

	return mustNew(conn, &Options{Verifier: &stubVerifier{identity: identity}, IsMember: isMember})
}

func bearer(req *http.Request) {
	req.Header.Set("Authorization", "Bearer token")
}

func TestAllowedGroup_AdmitsMembersAndAdminsOnly(t *testing.T) {
	t.Parallel()

	members := map[int64]bool{1: true}
	isMember := func(_ context.Context, id int64) (bool, error) { return members[id], nil }

	if rec := get(t, groupAPI(t, &gitlabclient.Identity{ID: 1}, isMember), "/api/v1/leaderboard", bearer); rec.Code != http.StatusOK {
		t.Errorf("expected a member to be served, got %d", rec.Code)
	}

	if rec := get(t, groupAPI(t, &gitlabclient.Identity{ID: 2}, isMember), "/api/v1/leaderboard", bearer); rec.Code != http.StatusForbidden {
		t.Errorf("expected a non-member to be refused with 403, got %d", rec.Code)
	}

	if rec := get(t, groupAPI(t, &gitlabclient.Identity{ID: 3, IsAdmin: true}, isMember), "/api/v1/leaderboard", bearer); rec.Code != http.StatusOK {
		t.Errorf("expected an instance admin to be served, got %d", rec.Code)
	}

	failing := func(context.Context, int64) (bool, error) { return false, errors.New("gitlab down") }
	if rec := get(t, groupAPI(t, &gitlabclient.Identity{ID: 1}, failing), "/api/v1/leaderboard", bearer); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("expected an unanswerable membership check to be 503, got %d", rec.Code)
	}
}

func TestMe_DescribesTheCaller(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 1350)

	policy, err := exclusion.NewPolicy(true, nil, "")
	if err != nil {
		t.Fatal(err)
	}

	api := mustNew(conn, &Options{
		Verifier:   &stubVerifier{identity: &gitlabclient.Identity{ID: 42, Username: "alice", AvatarURL: "https://gitlab.example.com/a.png"}},
		Exclusions: exclusion.NewFilter(conn, policy, nil, true),
	})

	if rec := get(t, api, MePath); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when not signed in, got %d", rec.Code)
	}

	rec := get(t, api, MePath, bearer)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	me := decode[Me](t, rec)
	if me.Username != "alice" || me.AvatarURL != "https://gitlab.example.com/a.png" || me.GitLabUserID != 42 || me.Record == nil || me.Record.ExpTotal != 1350 || me.Record.Rank != 1 {
		t.Fatalf("unexpected identity: %+v", me)
	}

	if me.Participation == nil || me.Participation.Excluded || !me.Participation.Allowed {
		t.Fatalf("unexpected participation: %+v", me.Participation)
	}
}

func TestMe_SignedInWithNothingEarnedIsNotAnError(t *testing.T) {
	t.Parallel()

	api := mustNew(testConn(t), &Options{Verifier: &stubVerifier{identity: &gitlabclient.Identity{ID: 9, Username: "new"}}})

	rec := get(t, api, MePath, bearer)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	if me := decode[Me](t, rec); me.Record != nil || me.Username != "new" {
		t.Fatalf("expected a null record for a newcomer, got %+v", me)
	}
}

func TestMe_NeverShowsSomebodyWhoseUsernameIsTheCallersID(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 7, "9", 500)

	api := mustNew(conn, &Options{Verifier: &stubVerifier{identity: &gitlabclient.Identity{ID: 9, Username: "new"}}})

	rec := get(t, api, MePath, bearer)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	if me := decode[Me](t, rec); me.Record != nil {
		t.Fatalf("expected no record for user 9, got user %d's: %+v", me.Record.GitLabUserID, me.Record)
	}
}

func TestMe_AbsentWithoutAuthentication(t *testing.T) {
	t.Parallel()

	if rec := get(t, openAPI(testConn(t)), MePath); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when the instance has no sign-in, got %d", rec.Code)
	}
}

func TestLogout_ForgetsTheCachedIdentity(t *testing.T) {
	t.Parallel()

	inner := &stubVerifier{identity: &gitlabclient.Identity{ID: 1}}

	api := mustNew(testConn(t), &Options{
		Verifier:         inner,
		IdentityCacheTTL: time.Hour,
		OAuth:            &OAuthOptions{GitLabURL: fakeGitLab(t, grantRefresh).URL, PublicURL: "https://achievements.example.com", ClientID: "id"},
	})

	id, _, err := api.sessions.create(t.Context(), sessionTokens{AccessToken: "session-token", RefreshToken: "r"})
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	cache := asCache(t, api.auth.verifier)
	mustVerify(t, cache, "session-token")

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, LogoutPath, http.NoBody)
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: id})
	api.Handler().ServeHTTP(httptest.NewRecorder(), req)

	if _, ok := cache.lookup(sha256Of("session-token")); ok {
		t.Fatal("expected logout to drop the session's token from the identity cache")
	}
}
