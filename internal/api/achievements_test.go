package api

import (
	"bytes"
	"net/http"
	"testing"
	"time"

	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

func TestAchievements_ServesTheCatalogGroupedInCatalogOrder(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	seedDefinition(t, conn, "pushes", 2, 10, 20, "assets/push.png")
	seedDefinition(t, conn, "commits", 1, 1, 10, "assets/commit.png")
	seedDefinition(t, conn, "pushes", 1, 1, 10, "assets/push.png")
	seedDefinition(t, conn, "retired_criteria", 1, 1, 5, "")

	got := decode[Catalog](t, get(t, openAPI(conn), "/api/v1/achievements"))

	if len(got.Criteria) != 3 {
		t.Fatalf("expected three criteria, got %+v", got.Criteria)
	}

	commits, pushes, retired := got.Criteria[0], got.Criteria[1], got.Criteria[2]

	if commits.CriteriaKey != "commits" || commits.Category != "git" || commits.Title != "Committer" ||
		commits.IconURL != "/api/v1/achievements/commits/icon" {
		t.Errorf("unexpected commits row: %+v", commits)
	}

	if pushes.CriteriaKey != "pushes" || len(pushes.Tiers) != 2 || pushes.Tiers[0].Tier != 1 || pushes.Tiers[1].Threshold != 10 {
		t.Errorf("expected pushes with its tiers in order, got %+v", pushes)
	}

	if retired.CriteriaKey != "retired_criteria" || retired.Category != "" || retired.IconURL != "" {
		t.Errorf("expected a criteria gone from the catalog to be listed last, uncategorized, got %+v", retired)
	}
}

func TestAchievementIcon_ServesTheEmbeddedImage(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	rec := get(t, openAPI(conn), "/api/v1/achievements/commits/icon")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	if rec.Header().Get("Content-Type") != "image/png" || rec.Header().Get("Cache-Control") == "" || rec.Header().Get("ETag") == "" {
		t.Errorf("unexpected headers: %v", rec.Header())
	}

	if !bytes.HasPrefix(rec.Body.Bytes(), []byte("\x89PNG")) {
		t.Error("expected a PNG body")
	}

	// The binary knows nothing of a criteria gone from the catalog, even
	// one the database still holds an image path for.
	seedDefinition(t, conn, "retired_criteria", 1, 1, 5, "assets/commit.png")

	for _, path := range []string{"/api/v1/achievements/retired_criteria/icon", "/api/v1/achievements/nope/icon"} {
		if rec = get(t, openAPI(conn), path); rec.Code != http.StatusNotFound {
			t.Errorf("expected 404 for %s, got %d", path, rec.Code)
		}
	}
}

func TestAchievementIcon_RevalidatesWithTheETag(t *testing.T) {
	t.Parallel()

	api := openAPI(testConn(t))

	etag := get(t, api, "/api/v1/achievements/commits/icon").Header().Get("ETag")

	rec := get(t, api, "/api/v1/achievements/commits/icon", func(req *http.Request) {
		req.Header.Set("If-None-Match", etag)
	})
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Errorf("expected a bodiless 304 for a matching ETag, got %d with %d bytes", rec.Code, rec.Body.Len())
	}
}

// An <img> tag cannot send a bearer token, so the icon has to load without
// one even where the rest of the API needs it.
func TestAchievementIcon_ServedWithoutACredential(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	verifier := &stubVerifier{identity: &gitlabclient.Identity{ID: 1, Username: "caller"}}
	api := authenticatedAPI(t, conn, verifier)

	if rec := get(t, api, "/api/v1/achievements/commits/icon"); rec.Code != http.StatusOK {
		t.Errorf("expected the icon without a credential, got %d", rec.Code)
	}

	if verifier.calls.Load() != 0 {
		t.Errorf("expected no GitLab verification for an icon, got %d calls", verifier.calls.Load())
	}

	if rec := get(t, api, "/api/v1/achievements"); rec.Code != http.StatusUnauthorized {
		t.Errorf("expected the catalog itself to stay behind authentication, got %d", rec.Code)
	}
}

func TestRankings_CarryTheStoredAvatar(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	const avatar = "https://gitlab.example.com/uploads/alice.png"

	alice := seedUser(t, conn, 42, "alice", 50)
	if err := conn.Model(&appdb.User{}).Where("id = ?", alice).Update("avatar_url", avatar).Error; err != nil {
		t.Fatalf("failed to set avatar: %v", err)
	}

	seedAwardAt(t, conn, alice, seedDefinition(t, conn, "commits", 1, 1, 50, "").ID, time.Now().UTC())
	seedCounter(t, conn, alice, "commits", 3)

	allTime := decode[Leaderboard](t, get(t, openAPI(conn), "/api/v1/leaderboard"))
	week := decode[Leaderboard](t, get(t, openAPI(conn), "/api/v1/leaderboard?period=week"))
	criteria := decode[CriteriaLeaderboard](t, get(t, openAPI(conn), "/api/v1/leaderboard/criteria/commits"))
	user := decode[Detail](t, get(t, openAPI(conn), "/api/v1/users/alice"))

	for name, got := range map[string]string{
		"all time": allTime.Entries[0].AvatarURL,
		"week":     week.Entries[0].AvatarURL,
		"criteria": criteria.Entries[0].AvatarURL,
		"user":     user.AvatarURL,
	} {
		if got != avatar {
			t.Errorf("expected the %s ranking to carry the avatar, got %q", name, got)
		}
	}
}
