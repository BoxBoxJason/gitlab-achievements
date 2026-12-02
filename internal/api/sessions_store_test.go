package api

import (
	"errors"
	"testing"
	"time"

	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func TestSessions_RoundTripsAToken(t *testing.T) {
	t.Parallel()

	s := testSessions(t)

	id, _, err := s.create(t.Context(), sessionTokens{AccessToken: "gitlab-token", Expiry: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	got, err := s.loadToken(t.Context(), id)
	if err != nil {
		t.Fatalf("expected the session to resolve, got: %v", err)
	}

	if got != "gitlab-token" {
		t.Errorf("expected the stored token back, got %q", got)
	}
}

// A guessable session identifier is a session anyone can take.
func TestSessions_IdentifiersAreUnpredictable(t *testing.T) {
	t.Parallel()

	s := testSessions(t)
	seen := make(map[string]bool)

	for range 100 {
		id, _, err := s.create(t.Context(), sessionTokens{AccessToken: "token", Expiry: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}

		if seen[id] {
			t.Fatalf("expected unique session identifiers, saw %q twice", id)
		}

		seen[id] = true
	}
}

// Expiry is enforced in the query, so an aged-out session is refused even
// if pruning has not yet run.
func TestSessions_RefusesAnExpiredSessionBeforePruning(t *testing.T) {
	t.Parallel()

	s := testSessions(t)

	id, _, err := s.create(t.Context(), sessionTokens{AccessToken: "token", Expiry: time.Now().Add(-time.Minute)})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	// A past expiry falls back to the default TTL, so force the row to be
	// genuinely stale rather than relying on that.
	if err = s.conn.Model(&appdb.Session{}).Where("id = ?", sessionKey(id)).Update("expires_at", time.Now().UTC().Add(-time.Hour)).Error; err != nil {
		t.Fatalf("failed to age the session: %v", err)
	}

	if _, err = s.loadToken(t.Context(), id); !errors.Is(err, errNoSession) {
		t.Errorf("expected an expired session to be refused, got: %v", err)
	}
}

func TestSessions_DestroyEndsTheSession(t *testing.T) {
	t.Parallel()

	s := testSessions(t)

	id, _, err := s.create(t.Context(), sessionTokens{AccessToken: "token", Expiry: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if err = s.destroy(t.Context(), id); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if _, err = s.loadToken(t.Context(), id); !errors.Is(err, errNoSession) {
		t.Errorf("expected the session to be gone, got: %v", err)
	}
}

// Logging out twice, or out of a session that expired in between, should
// leave the caller logged out rather than erroring.
func TestSessions_DestroyIsIdempotent(t *testing.T) {
	t.Parallel()

	s := testSessions(t)

	if err := s.destroy(t.Context(), "never-existed"); err != nil {
		t.Errorf("expected deleting a missing session to be a no-op, got: %v", err)
	}
}

func TestSessions_PruneRemovesOnlyExpiredRows(t *testing.T) {
	t.Parallel()

	s := testSessions(t)

	live, _, err := s.create(t.Context(), sessionTokens{AccessToken: "live", Expiry: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	dead, _, err := s.create(t.Context(), sessionTokens{AccessToken: "dead", Expiry: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if err = s.conn.Model(&appdb.Session{}).Where("id = ?", sessionKey(dead)).Update("expires_at", time.Now().UTC().Add(-time.Hour)).Error; err != nil {
		t.Fatalf("failed to age the session: %v", err)
	}

	pruned, err := s.prune(t.Context())
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if pruned != 1 {
		t.Errorf("expected one session pruned, got %d", pruned)
	}

	if _, err = s.loadToken(t.Context(), live); err != nil {
		t.Errorf("expected the live session to survive, got: %v", err)
	}
}
