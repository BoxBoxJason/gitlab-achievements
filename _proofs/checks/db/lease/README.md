# Only expired leases are taken over, and their holders have stopped

**Verdict: holds**, assuming one clock for every process and timers that fire on time.

## Statements

- **LEASE-1.** `takeLease` takes over an existing claim only once it has expired. Of concurrent takers of a free or expired lease, one gets it.
- **LEASE-2.** A holder that stops working by the expiry it last wrote is never running when another process takes its lease over.
- **LEASE-3.** Every holder stops by then: `AcquireLease` cancels the held context no later than the expiry of the last claim it wrote.
- **LEASE-5.** A failed insert is reported as "held by another process" only when a row holds the lease. Otherwise it is returned as an error.

Code: `takeLease`, `renewLease` and `touchLease` in `internal/db/lease.go`.

## Proof

*LEASE-1.*

- The takeover is one `UPDATE … WHERE name = ? AND expires_at < now`, so it changes only an expired claim. The database serializes such updates: the second of two concurrent takeovers finds the new expiry, and its `WHERE` excludes the row.
- Without a row, `Create` races on the unique index on `name`, and only one insert succeeds.

*LEASE-2.* By LEASE-1, a takeover happens at a `now` past the stored expiry, after the holder stopped.

*LEASE-3.* The expiry written by the claim, or by a renewal, is computed after the attempt began. The expiry timer is set to `claimed + ttl` and reset to `attempt + ttl` after each successful renewal. Both are at most the expiry that attempt wrote. The timer runs apart from the renewal, so a renewal that hangs does not delay it, and it calls `lost`.

*LEASE-5.* After a failed insert, `takeLease` counts the lease's rows, and returns `(false, nil)` only when there is one. ∎

## Machine check

`proof_test.go`, on file-backed SQLite:

- **Takeover.** 200 random scenarios, each with no row, a live claim or an expired one. One to four takers call `takeLease` concurrently. The check is that the lease is taken exactly once when free or expired and never when live, and that a live claim is left unchanged.
- **Failing insert.** With inserts failing, a held lease answers `(false, nil)` and an absent one returns an error.
- **Exclusivity.** A holder with a TTL of 150 to 400 ms has its renewals hang, at once or after a random delay. The contender holds the database's write lock while it polls `takeLease` inside its own transaction. When the contender gets the lease, the holder's context must be cancelled within 50 ms, which allows for scheduling.
