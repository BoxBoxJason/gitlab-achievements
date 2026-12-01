package api

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func TestSealer_RoundTripsAndBindsToTheRow(t *testing.T) {
	t.Parallel()

	sealer, err := newSealer("a-secret-long-enough-to-key-the-session-cipher")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	sealed, err := sealer.seal("glpat-secret", "row-a")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if strings.Contains(sealed, "glpat-secret") || !strings.HasPrefix(sealed, sealPrefix) {
		t.Fatalf("expected an opaque versioned ciphertext, got %q", sealed)
	}

	if opened, openErr := sealer.open(sealed, "row-a"); openErr != nil || opened != "glpat-secret" {
		t.Fatalf("expected the token back, got %q, %v", opened, openErr)
	}

	if _, err = sealer.open(sealed, "row-b"); !errors.Is(err, errUnsealable) {
		t.Errorf("expected a ciphertext moved to another row not to open, got %v", err)
	}

	tampered := sealed[:len(sealed)-2] + "AA"
	if _, err = sealer.open(tampered, "row-a"); !errors.Is(err, errUnsealable) {
		t.Errorf("expected a tampered ciphertext not to open, got %v", err)
	}

	other := mustSealer(t, "a-different-secret-for-another-deployment")
	if _, err = other.open(sealed, "row-a"); !errors.Is(err, errUnsealable) {
		t.Errorf("expected a different secret not to open it, got %v", err)
	}

	if empty, sealErr := sealer.seal("", "row-a"); sealErr != nil || empty != "" {
		t.Errorf("expected an absent token to stay absent, got %q, %v", empty, sealErr)
	}
}

func TestSessions_StoreNeitherTheCookieNorTheTokens(t *testing.T) {
	t.Parallel()

	store := testSessions(t)

	id, _, err := store.create(t.Context(), sessionTokens{
		AccessToken:  "access-plaintext",
		RefreshToken: "refresh-plaintext",
		Expiry:       time.Now().Add(2 * time.Hour),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var rows []appdb.Session
	if err = store.conn.Find(&rows).Error; err != nil || len(rows) != 1 {
		t.Fatalf("expected one row, got %d (%v)", len(rows), err)
	}

	row := rows[0]
	if row.ID == id || row.ID != sessionKey(id) {
		t.Error("expected the row keyed by the cookie's hash, not the cookie")
	}

	for _, stored := range []string{row.AccessToken, row.RefreshToken} {
		if strings.Contains(stored, "plaintext") {
			t.Errorf("expected tokens encrypted at rest, found %q", stored)
		}
	}

	tokens, err := store.load(t.Context(), id)
	if err != nil || tokens.AccessToken != "access-plaintext" || tokens.RefreshToken != "refresh-plaintext" {
		t.Fatalf("expected the tokens back, got %+v (%v)", tokens, err)
	}
}

func TestSessions_LifetimeDependsOnRenewability(t *testing.T) {
	t.Parallel()

	store := testSessions(t)
	tokenExpiry := time.Now().Add(2 * time.Hour)

	_, renewable, err := store.create(t.Context(), sessionTokens{AccessToken: "a", RefreshToken: "r", Expiry: tokenExpiry})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if time.Until(renewable) < config.DefaultSessionLifetime-time.Minute {
		t.Errorf("expected a renewable session to last its full lifetime, ends in %v", time.Until(renewable))
	}

	_, fixed, err := store.create(t.Context(), sessionTokens{AccessToken: "a", Expiry: tokenExpiry})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !fixed.Equal(tokenExpiry.UTC()) {
		t.Errorf("expected a session nothing can renew to end with its token, got %v want %v", fixed, tokenExpiry)
	}
}

func TestSessions_UnreadableRowsEndTheSession(t *testing.T) {
	t.Parallel()

	store := testSessions(t)

	id, _, err := store.create(t.Context(), sessionTokens{AccessToken: "a"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	rotated := mustSealer(t, "the-operator-rotated-the-session-secret-since")
	reader := &sessions{conn: store.conn, sealer: rotated, lifetime: config.DefaultSessionLifetime}

	if _, err = reader.load(t.Context(), id); !errors.Is(err, errNoSession) {
		t.Fatalf("expected a session sealed under an old secret to be gone, got %v", err)
	}

	var count int64
	store.conn.Model(&appdb.Session{}).Count(&count)

	if count != 0 {
		t.Errorf("expected the unreadable row to be deleted, %d left", count)
	}

	// A row from before tokens were sealed: raw identifier, plaintext token.
	legacy := appdb.Session{ID: sessionKey("legacy"), AccessToken: "plaintext", ExpiresAt: time.Now().Add(time.Hour)}
	if err = store.conn.Create(&legacy).Error; err != nil {
		t.Fatalf("failed to seed: %v", err)
	}

	if _, err = store.load(t.Context(), "legacy"); !errors.Is(err, errNoSession) {
		t.Errorf("expected a pre-encryption session to need a fresh login, got %v", err)
	}
}

// failUpdates makes every UPDATE on conn fail while the returned flag is
// set, standing in for the database going away between a renewal and its
// write; reads keep working.
func failUpdates(t *testing.T, conn *gorm.DB) *atomic.Bool {
	t.Helper()

	var failing atomic.Bool

	failing.Store(true)

	err := conn.Callback().Update().Before("gorm:update").Register("test:fail_updates", func(tx *gorm.DB) {
		if failing.Load() {
			tx.Error = errors.Join(tx.Error, errors.New("database unavailable"))
		}
	})
	if err != nil {
		t.Fatalf("failed to register callback: %v", err)
	}

	return &failing
}

func TestSessions_HoldRenewedTokensTheDatabaseRefused(t *testing.T) {
	t.Parallel()

	store := testSessions(t)

	id, _, err := store.create(t.Context(), sessionTokens{AccessToken: "old-access", RefreshToken: "spent"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	failing := failUpdates(t, store.conn)

	renewed := sessionTokens{AccessToken: "new-access", RefreshToken: "rotated"}
	if err = store.update(t.Context(), id, renewed); err == nil {
		t.Fatal("expected the failed write to be reported")
	}

	tokens, err := store.load(t.Context(), id)
	if err != nil || tokens.RefreshToken != "rotated" {
		t.Fatalf("expected the renewed tokens rather than the spent ones, got %+v (%v)", tokens, err)
	}

	failing.Store(false)

	if _, err = store.load(t.Context(), id); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// A store without the held copy reads only what reached the database.
	fresh := &sessions{conn: store.conn, sealer: store.sealer, lifetime: config.DefaultSessionLifetime}

	tokens, err = fresh.load(t.Context(), id)
	if err != nil || tokens.RefreshToken != "rotated" {
		t.Fatalf("expected the held tokens written back once the database answered, got %+v (%v)", tokens, err)
	}

	failing.Store(true)
	if err = store.update(t.Context(), id, sessionTokens{AccessToken: "newer", RefreshToken: "newer"}); err == nil {
		t.Fatal("expected the update to fail while the database is failing")
	}
	failing.Store(false)

	if err = store.destroy(t.Context(), id); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err = store.load(t.Context(), id); !errors.Is(err, errNoSession) {
		t.Errorf("expected held tokens not to outlive a logout, got %v", err)
	}
}

// mustSealer builds a sealer for secret.
func mustSealer(t *testing.T, secret string) *sealer {
	t.Helper()

	built, err := newSealer(secret)
	if err != nil {
		t.Fatal(err)
	}

	return built
}
