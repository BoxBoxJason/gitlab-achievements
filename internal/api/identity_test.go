package api

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

func TestCachingVerifier_AsksGitLabOncePerWindow(t *testing.T) {
	t.Parallel()

	inner := &stubVerifier{identity: &gitlabclient.Identity{ID: 1, Username: "alice"}}
	now := time.Now()

	cache, ok := newCachingVerifier(inner, time.Minute).(*cachingVerifier)
	if !ok {
		t.Fatal("expected a caching verifier for a positive TTL")
	}

	cache.now = func() time.Time { return now }

	for range 5 {
		identity, err := cache.Verify(t.Context(), "token")
		if err != nil || identity.Username != "alice" {
			t.Fatalf("unexpected result: %+v, %v", identity, err)
		}
	}

	if inner.calls.Load() != 1 {
		t.Fatalf("expected one GitLab call inside the window, got %d", inner.calls.Load())
	}

	now = now.Add(time.Minute)

	mustVerify(t, cache, "token")

	if inner.calls.Load() != 2 {
		t.Fatalf("expected the identity to be asked about again once the window passed, got %d", inner.calls.Load())
	}

	cache.forget("token")

	mustVerify(t, cache, "token")

	if inner.calls.Load() != 3 {
		t.Fatalf("expected a forgotten token to be asked about again, got %d", inner.calls.Load())
	}
}

func TestCachingVerifier_NeverCachesRejectedTokens(t *testing.T) {
	t.Parallel()

	inner := &stubVerifier{err: gitlabclient.ErrInvalidToken}
	cache := newCachingVerifier(inner, time.Minute)

	for range 3 {
		if _, err := cache.Verify(t.Context(), "bad"); !errors.Is(err, gitlabclient.ErrInvalidToken) {
			t.Fatalf("expected the rejection passed through, got %v", err)
		}
	}

	if inner.calls.Load() != 3 {
		t.Fatalf("expected every failure to be asked about again, got %d calls", inner.calls.Load())
	}
}

// Being outside the allowed group is cached like a success, or every
// request a non-member sent would cost a membership lookup on the read
// token.
func TestCachingVerifier_CachesAGroupRefusalForTheWindow(t *testing.T) {
	t.Parallel()

	inner := &stubVerifier{err: fmt.Errorf("%w: user 2 is not in the allowed group", ErrForbidden)}
	now := time.Now()

	cache := asCache(t, newCachingVerifier(inner, time.Minute))
	cache.now = func() time.Time { return now }

	for range 25 {
		if _, err := cache.Verify(t.Context(), "outsider"); !errors.Is(err, ErrForbidden) {
			t.Fatalf("expected the refusal passed through, got %v", err)
		}
	}

	if inner.calls.Load() != 1 {
		t.Fatalf("expected one lookup inside the window, got %d", inner.calls.Load())
	}

	now = now.Add(time.Minute)
	inner.err = nil
	inner.identity = &gitlabclient.Identity{ID: 2}

	if _, err := cache.Verify(t.Context(), "outsider"); err != nil {
		t.Fatalf("expected a user added to the group admitted once the window passed, got %v", err)
	}
}

func TestCachingVerifier_StaysBounded(t *testing.T) {
	t.Parallel()

	cache := asCache(t, newCachingVerifier(&stubVerifier{identity: &gitlabclient.Identity{ID: 1}}, time.Hour))

	for index := range identityCacheEntries + 50 {
		mustVerify(t, cache, "token-"+string(rune(index)))
	}

	if len(cache.entries) > identityCacheEntries {
		t.Fatalf("expected at most %d entries, got %d", identityCacheEntries, len(cache.entries))
	}
}

func TestCachingVerifier_EvictsTheOldestWhenFull(t *testing.T) {
	t.Parallel()

	cache := asCache(t, newCachingVerifier(&stubVerifier{identity: &gitlabclient.Identity{ID: 1}}, time.Hour))
	now := time.Now()
	cache.now = func() time.Time { return now }

	token := func(index int) string { return fmt.Sprintf("token-%d", index) }
	cached := func(index int) bool {
		_, ok := cache.entries[sha256.Sum256([]byte(token(index)))]

		return ok
	}

	for index := range identityCacheEntries {
		mustVerify(t, cache, token(index))

		now = now.Add(time.Millisecond)
	}

	// The oldest is forgotten and stored again, so it is now the newest,
	// and its first place in the queue must not take the fresh entry out.
	cache.forget(token(0))
	mustVerify(t, cache, token(0))
	mustVerify(t, cache, token(identityCacheEntries))

	if !cached(0) || !cached(identityCacheEntries) {
		t.Fatal("expected the newest entries kept")
	}

	if cached(1) {
		t.Fatal("expected the oldest live entry evicted to make room")
	}

	if len(cache.entries) != identityCacheEntries {
		t.Fatalf("expected the cache full at %d entries, got %d", identityCacheEntries, len(cache.entries))
	}

	now = now.Add(time.Hour)
	mustVerify(t, cache, token(-1))

	if len(cache.entries) != 1 || len(cache.order) != 1 {
		t.Fatalf("expected everything expired swept, got %d entries and %d queued", len(cache.entries), len(cache.order))
	}
}

func TestCachingVerifier_DisabledWithAZeroTTL(t *testing.T) {
	t.Parallel()

	inner := &stubVerifier{identity: &gitlabclient.Identity{ID: 1}}

	if got := newCachingVerifier(inner, 0); got != Verifier(inner) {
		t.Fatal("expected a zero TTL to leave the verifier uncached")
	}
}

// asCache returns verifier as a *cachingVerifier.
func asCache(t *testing.T, verifier Verifier) *cachingVerifier {
	t.Helper()

	cache, ok := verifier.(*cachingVerifier)
	if !ok {
		t.Fatalf("expected a caching verifier, got %T", verifier)
	}

	return cache
}

// mustVerify verifies token through cache, failing the test on error.
func mustVerify(t *testing.T, cache *cachingVerifier, token string) {
	t.Helper()

	if _, err := cache.Verify(t.Context(), token); err != nil {
		t.Fatalf("unexpected verification error: %v", err)
	}
}
