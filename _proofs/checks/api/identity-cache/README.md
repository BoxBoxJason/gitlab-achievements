# The identity cache is bounded and honours its TTL

**Verdict: holds.**

## Statements

- **CACHE-1.** `cachingVerifier` never holds more than `identityCacheEntries` entries.
- **CACHE-2.** `Verify` answers from the cache only with an answer stored less than `ttl` earlier.

Code: `lookup`, `store`, `evict` and `forget` in `internal/api/identity.go`.

## Proof

All four functions run under `mu`.

*CACHE-1.* Invariant: every entry `(key, expires)` has a record `(key, expires)` in `order`.

- `store` adds an entry and appends its record.
- `lookup` and `forget` only delete entries.
- `evict` drops the front record, deleting the entry only when its expiry equals the record's. An entry stored again since has a later record, further back in `order`.

`evict` stops when `order` is empty or when the front record is live and `len(entries) < identityCacheEntries`. When `order` is empty, the invariant leaves no entry. Either way `evict` returns with fewer than `identityCacheEntries` entries, and `store` adds one.

*CACHE-2.* `store` sets `expires = now + ttl`. `lookup` returns an entry only while `now < expires`, and deletes it otherwise. ∎

## Machine check

`proof_test.go` drives a `cachingVerifier` with a fake clock and inner verifier through 150,000 random lookups of 30,000 tokens, forgets and clock advances. The inner verifier accepts some tokens, refuses some as outside the group and fails others. The check fails if the cache never reaches `identityCacheEntries`. After each step it checks the size bound, and that an answer served without calling the inner verifier was stored less than `ttl` before.
