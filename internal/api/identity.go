package api

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

const (
	// identityCacheEntries bounds the identity cache.
	identityCacheEntries = 10_000
)

// ErrForbidden reports a credential GitLab accepted for an identity this
// API does not serve: one outside the allowed group.
var ErrForbidden = errors.New("not allowed to use this api")

// MembershipChecker reports whether a GitLab user belongs to the group the
// API is restricted to, inherited membership included.
type MembershipChecker func(ctx context.Context, gitlabUserID int64) (bool, error)

// authorizingVerifier restricts a Verifier to members of one group and
// instance administrators.
type authorizingVerifier struct {
	inner    Verifier
	isMember MembershipChecker
}

// Verify resolves token, then checks the identity behind it is allowed.
func (v *authorizingVerifier) Verify(ctx context.Context, token string) (*gitlabclient.Identity, error) {
	identity, err := v.inner.Verify(ctx, token)
	if err != nil {
		return nil, err //nolint:wrapcheck // the inner verifier's error is the answer, unchanged
	}

	if identity.IsAdmin {
		return identity, nil
	}

	member, err := v.isMember(ctx, identity.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to check group membership for user %d: %w", identity.ID, err)
	}

	if !member {
		return nil, fmt.Errorf("%w: user %d is not in the allowed group", ErrForbidden, identity.ID)
	}

	return identity, nil
}

// cachingVerifier caches successful verifications, and refusals for being
// outside the allowed group, for ttl. Other failures are not cached. Tokens
// are keyed by their SHA-256.
type cachingVerifier struct {
	inner   Verifier
	entries map[[sha256.Size]byte]cachedIdentity
	now     func() time.Time
	// order lists keys in the order they were stored, which is also the order
	// they expire in. It may name keys that were since removed or stored
	// again.
	order []queuedKey
	ttl   time.Duration
	mu    sync.Mutex
}

// identityForgetter is a Verifier that remembers identities and can be told
// to drop one, which is what logout needs without knowing the cache's type.
type identityForgetter interface {
	forget(token string)
}

type cachedIdentity struct {
	expires time.Time
	// denial is the ErrForbidden the token was refused with, when it was;
	// identity is then unset.
	denial   error
	identity gitlabclient.Identity
}

type queuedKey struct {
	expires time.Time
	key     [sha256.Size]byte
}

// newCachingVerifier wraps inner, or returns it unwrapped when ttl is not
// positive.
func newCachingVerifier(inner Verifier, ttl time.Duration) Verifier {
	if ttl <= 0 {
		return inner
	}

	return &cachingVerifier{
		inner:   inner,
		ttl:     ttl,
		entries: map[[sha256.Size]byte]cachedIdentity{},
		now:     time.Now,
	}
}

// Verify answers from the cache when it can, and from inner otherwise.
func (v *cachingVerifier) Verify(ctx context.Context, token string) (*gitlabclient.Identity, error) {
	key := sha256.Sum256([]byte(token))

	if entry, ok := v.lookup(key); ok {
		if entry.denial != nil {
			return nil, entry.denial
		}

		return &entry.identity, nil
	}

	identity, err := v.inner.Verify(ctx, token)
	if errors.Is(err, ErrForbidden) {
		v.store(key, &cachedIdentity{denial: err})
	}

	if err != nil {
		return nil, err //nolint:wrapcheck // the inner verifier's error is the answer, unchanged
	}

	v.store(key, &cachedIdentity{identity: *identity})

	return identity, nil
}

// forget drops token from the cache, so a session that just logged out is
// not still honored through it.
func (v *cachingVerifier) forget(token string) {
	key := sha256.Sum256([]byte(token))

	v.mu.Lock()
	delete(v.entries, key)
	v.mu.Unlock()
}

func (v *cachingVerifier) lookup(key [sha256.Size]byte) (cachedIdentity, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.entries[key]
	if !ok {
		return cachedIdentity{}, false
	}

	if !v.now().Before(entry.expires) {
		delete(v.entries, key)

		return cachedIdentity{}, false
	}

	return entry, true
}

// store remembers entry under key for ttl.
func (v *cachingVerifier) store(key [sha256.Size]byte, entry *cachedIdentity) {
	v.mu.Lock()
	defer v.mu.Unlock()

	now := v.now()
	v.evict(now)

	expires := now.Add(v.ttl)
	entry.expires = expires
	v.entries[key] = *entry
	v.order = append(v.order, queuedKey{key: key, expires: expires})
}

// evict drops expired entries from the front of order, then the oldest
// live ones while the cache is full.
//
// Proof: CACHE-1 in _proofs/checks/api/identity-cache/README.md.
func (v *cachingVerifier) evict(now time.Time) {
	for len(v.order) > 0 {
		oldest := v.order[0]
		if now.Before(oldest.expires) && len(v.entries) < identityCacheEntries {
			return
		}

		v.order[0] = queuedKey{}
		v.order = v.order[1:]

		// The key may have been forgotten, or stored again since and queued
		// further back; only the entry this queued key stands for goes.
		if entry, ok := v.entries[oldest.key]; ok && entry.expires.Equal(oldest.expires) {
			delete(v.entries, oldest.key)
		}
	}
}
