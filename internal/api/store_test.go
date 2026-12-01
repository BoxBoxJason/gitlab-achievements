package api

import (
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func testConn(t *testing.T) *gorm.DB {
	t.Helper()

	conn, err := appdb.Open("sqlite://:memory:")
	if err != nil {
		t.Fatalf("failed to open in-memory test database: %v", err)
	}

	if err = appdb.Migrate(conn); err != nil {
		t.Fatalf("failed to migrate test database: %v", err)
	}

	return conn
}

// seedUser creates a user row and returns its local ID.
func seedUser(t *testing.T, conn *gorm.DB, gitlabUserID int64, username string, exp int64) int64 {
	t.Helper()

	user := appdb.User{GitLabUserID: gitlabUserID, Username: username, ExpTotal: exp}
	if err := conn.Create(&user).Error; err != nil {
		t.Fatalf("failed to seed user %q: %v", username, err)
	}

	return user.ID
}

// seedAward creates a commits definition and an award of it to userID.
func seedAward(t *testing.T, conn *gorm.DB, userID, tier, threshold, exp int64, status appdb.AwardStatus) {
	t.Helper()

	const criteria = "commits"

	definition := appdb.AchievementDefinition{
		CriteriaKey:         criteria,
		Name:                criteria + " tier",
		Description:         "earned by doing things",
		GitLabAchievementID: tier*1000 + int64(len(criteria)),
		Tier:                tier,
		Threshold:           threshold,
		ExpReward:           exp,
	}
	if err := conn.Create(&definition).Error; err != nil {
		t.Fatalf("failed to seed definition: %v", err)
	}

	award := appdb.Award{
		AwardedAt:               time.Now().UTC(),
		Status:                  status,
		UserID:                  userID,
		AchievementDefinitionID: definition.ID,
	}
	if err := conn.Create(&award).Error; err != nil {
		t.Fatalf("failed to seed award: %v", err)
	}
}

// seedCounter creates a progress counter for userID.
func seedCounter(t *testing.T, conn *gorm.DB, userID int64, criteria string, count int64) {
	t.Helper()

	counter := appdb.ProgressCounter{CriteriaKey: criteria, UserID: userID, Count: count}
	if err := conn.Create(&counter).Error; err != nil {
		t.Fatalf("failed to seed counter: %v", err)
	}
}

func TestLookup_ResolvesByGitLabUserID(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 100)

	s := &store{conn: conn}

	got, err := s.Summary(t.Context(), "42")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if got.Username != "alice" {
		t.Errorf("expected to resolve user 42 to alice, got %q", got.Username)
	}
}

func TestLookup_ResolvesByUsername(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 100)

	s := &store{conn: conn}

	got, err := s.Summary(t.Context(), "alice")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if got.GitLabUserID != 42 {
		t.Errorf("expected to resolve alice to user 42, got %d", got.GitLabUserID)
	}
}

// A GitLab username may legally be all digits, so an all-digit ref is
// ambiguous. The ID reading wins, since that is what a programmatic caller
// almost always holds.
func TestLookup_PrefersUserIDOverAnAllDigitUsername(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 7, "7", 10)
	seedUser(t, conn, 99, "somebody", 20)

	// Give the user whose *username* is "7" a different GitLab ID, and give
	// the ID 7 to somebody else entirely.
	if err := conn.Model(&appdb.User{}).Where("username = ?", "7").Update("git_lab_user_id", 1234).Error; err != nil {
		t.Fatalf("failed to prepare the collision: %v", err)
	}

	if err := conn.Model(&appdb.User{}).Where("username = ?", "somebody").Update("git_lab_user_id", 7).Error; err != nil {
		t.Fatalf("failed to prepare the collision: %v", err)
	}

	s := &store{conn: conn}

	got, err := s.Summary(t.Context(), "7")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if got.Username != "somebody" {
		t.Errorf("expected %q to resolve as a user ID (somebody), got username %q", "7", got.Username)
	}
}

// An all-numeric username still resolves when no user holds that ID, which
// is what makes the ID-first rule safe rather than merely convenient.
func TestLookup_FallsBackToAnAllDigitUsernameWhenNoSuchIDExists(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 500, "1234", 60)

	s := &store{conn: conn}

	got, err := s.Summary(t.Context(), "1234")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if got.GitLabUserID != 500 {
		t.Errorf("expected the all-digit username to resolve, got user %d", got.GitLabUserID)
	}
}

// "0" is not a valid GitLab user ID, and must not be allowed to build a
// query with no WHERE clause at all.
func TestLookup_DoesNotMatchAnArbitraryUserForRefZero(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 100)

	s := &store{conn: conn}

	_, err := s.Summary(t.Context(), "0")
	if !errors.Is(err, ErrUserUnknown) {
		t.Errorf("expected ref %q to resolve to nobody, got: %v", "0", err)
	}
}

// The engine rewrites users.username on rename, so a lookup by the current
// name has to find them.
func TestLookup_ResolvesARenamedUserUnderTheirCurrentName(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 42, "alice", 100)

	if err := conn.Model(&appdb.User{}).Where("git_lab_user_id = ?", 42).Update("username", "alice-renamed").Error; err != nil {
		t.Fatalf("failed to rename: %v", err)
	}

	s := &store{conn: conn}

	got, err := s.Summary(t.Context(), "alice-renamed")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if got.GitLabUserID != 42 {
		t.Errorf("expected the renamed user to resolve, got %d", got.GitLabUserID)
	}
}

// A rename followed by somebody else claiming the freed name leaves two rows
// under it until the renamed user's next event. The name belongs to whoever
// carried it last, not to the oldest row.
func TestLookup_ResolvesAReusedUsernameToItsLatestHolder(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	seedUser(t, conn, 30, "carol", 100)
	seedUser(t, conn, 40, "carol", 50)

	earlier := time.Now().UTC().Add(-time.Hour)
	if err := conn.Model(&appdb.User{}).Where("git_lab_user_id = ?", 30).UpdateColumn("updated_at", earlier).Error; err != nil {
		t.Fatalf("failed to age the stale row: %v", err)
	}

	s := &store{conn: conn}

	got, err := s.Summary(t.Context(), "carol")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if got.GitLabUserID != 40 {
		t.Errorf("expected the name's latest holder (40), got %d", got.GitLabUserID)
	}
}

func TestLookup_ReportsAnUnknownUser(t *testing.T) {
	t.Parallel()

	s := &store{conn: testConn(t)}

	_, err := s.Summary(t.Context(), "nobody")
	if !errors.Is(err, ErrUserUnknown) {
		t.Errorf("expected ErrUserUnknown, got: %v", err)
	}
}
