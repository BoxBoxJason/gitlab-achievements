//proof:target internal/api

package api

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// identityCacheInner verifies tokens by their number: multiples of 7 are
// refused for being outside the group, multiples of 11 fail otherwise.
type identityCacheInner struct {
	calls map[string]int
}

func (v *identityCacheInner) Verify(_ context.Context, token string) (*gitlabclient.Identity, error) {
	v.calls[token]++

	number, _ := strconv.Atoi(token)

	switch {
	case number%7 == 0:
		return nil, fmt.Errorf("%w: %s", ErrForbidden, token)
	case number%11 == 0:
		return nil, errors.New("gitlab is down")
	}

	return &gitlabclient.Identity{ID: int64(number), Username: token}, nil
}

// TestProofIdentityCache checks CACHE-1 and CACHE-2 over random lookups of
// more tokens than the cache holds, forgets and clock advances: the cache
// never holds more than identityCacheEntries, and answers from it only within
// the TTL of the answer being stored.
func TestProofIdentityCache(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(51, 52))
	inner := &identityCacheInner{calls: map[string]int{}}
	now := time.Date(2024, time.May, 3, 10, 0, 0, 0, time.UTC)
	ttl := time.Minute

	verifier, ok := newCachingVerifier(inner, ttl).(*cachingVerifier)
	if !ok {
		t.Fatal("expected a caching verifier")
	}

	verifier.now = func() time.Time { return now }
	stored := map[string]time.Time{}
	largest := 0

	for step := range 150_000 {
		token := strconv.Itoa(1 + random.IntN(3*identityCacheEntries))

		switch random.IntN(20) {
		case 0:
			now = now.Add(time.Duration(random.Int64N(int64(ttl / 1000))))
			if random.IntN(500) == 0 {
				now = now.Add(ttl)
			}
		case 1:
			verifier.forget(token)
			delete(stored, token)
		default:
			before := inner.calls[token]

			_, err := verifier.Verify(t.Context(), token)
			if err != nil && !errors.Is(err, ErrForbidden) && err.Error() != "gitlab is down" {
				t.Fatal(err)
			}

			if inner.calls[token] == before {
				at, known := stored[token]
				if !known || !now.Before(at.Add(ttl)) {
					t.Fatalf("step %d: %s answered from the cache at %s, stored at %v", step, token, now, at)
				}
			} else if err == nil || errors.Is(err, ErrForbidden) {
				stored[token] = now
			}
		}

		if len(verifier.entries) > identityCacheEntries {
			t.Fatalf("step %d: the cache holds %d entries", step, len(verifier.entries))
		}

		largest = max(largest, len(verifier.entries))
	}

	if largest < identityCacheEntries {
		t.Fatalf("the cache never filled up: at most %d entries", largest)
	}
}
