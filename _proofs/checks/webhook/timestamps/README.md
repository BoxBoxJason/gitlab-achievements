# Webhook timestamps are bounded by the delivery

**Verdict: holds.**

## Statements

- **HOOK-TIME-1.** For every `raw` and `receivedAt`, `parseActionTime(raw, receivedAt)` lies within an hour of `receivedAt`. It is the payload's time when that parses and lies within the hour.
- **HOOK-TIME-2.** `mergedFast(created, merged)` holds exactly when both times parse and `0 ≤ merged − created ≤ fastMergeWindow`, an hour.

Code: `internal/webhook/timestamps.go`, `mergedFast` in `normalize_merge.go`.

## Proof

*HOOK-TIME-1.*

- An unparsable `raw` gives `receivedAt`.
- Otherwise the parsed time `p` is returned when `|p − receivedAt| ≤ maxActionSkew`, an hour.
- Otherwise `receivedAt` is returned, in `p`'s location, which is the same instant.

*HOOK-TIME-2.* `mergedFast` returns false unless both times parse, then returns `0 ≤ merged − created ≤ fastMergeWindow`. ∎

## Machine check

`proof_test.go` checks both statements on 200,000 random pairs: timestamps within two hours of a delivery in every layout GitLab writes, one it does not, random offsets, and empty or garbage strings.
