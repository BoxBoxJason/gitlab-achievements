# Invariants

The invariants the code relies on without stating them, proven in [Lean 4](https://lean-lang.org/).

```bash
make proofs   # needs elan (https://github.com/leanprover/elan) and Go
```

## Layout

| Path | Holds |
| --- | --- |
| `Proofs/<Domain>/<Topic>.lean` | One topic's model and theorems. |
| `gen/` | Writes `Proofs/Catalog/Data.lean` from the catalog and engine. |

Domains: `Engine`, `Catalog`, `Events`, `Webhook`, `Sync` (reconcile, backfill, pipeline history), `Db`, `Bootstrap`, `Exclusion`, `Api`.

## What a proof covers

The theorems are about Lean models of the Go code. Except for the catalog tables, which are generated, a model matches its code by review only: **change the model in the same pull request as the code it describes.**

Assumed, not proven:

- GitLab's API behaves as the code expects (ordering, pagination, filters, listings).
- Database transactions on one user's rows are serialized, and unique indexes hold.
- The standard library and dependencies (AES-GCM, HKDF, `net/url`, `regexp`) are correct.
- Processes sharing a database read the same time.

Not modeled: session storage and token renewal, the sealed-token binding, webhook hook registration and cleanup, configuration validation other than look-back over interval, the frontend file server, the Vue frontend and the Helm chart.

## Adding one

1. State it in the matching `Proofs/<Domain>/<Topic>.lean`, with a doc comment opening `**ID.**`. Import a new file in `Proofs.lean`.
2. Add its row below.
3. Name the ID in the doc comment of the Go symbol it covers.
4. If it turns out not to hold, fix the code and add a regression test, then prove the fixed behaviour.

## Proven

| ID | Invariant |
| --- | --- |
| ENG-DEDUP-1, 2 | Reprocessing a key changes no counter or award; keys stay processed. |
| ENG-COUNT-1, 2 | Counters never decrease and equal the weight of the distinct events. |
| ENG-AWARD-1, 2 | With unchanging definitions, held tiers are exactly the reached ones, each once. |
| ENG-AWARD-3 | After a sync, every tier a participant has reached is held. |
| ENG-EXP-1, 2, 3 | Awarding, recomputing and a completed sync leave EXP accurate. |
| ENG-EXP-4 | A sync repairs what an interrupted one left stale. |
| ENG-EXP-5 | Removing achievements leaves EXP accurate. |
| ENG-DAYS-1, 2, 3, 4 | Incremental day counters equal a recomputation, never decrease, one row per date; night-owl and early-bird exclude each other. |
| ENG-STREAK-1, 2 | Both the incremental and the full computation give the longest run. |
| ENG-STREAK-3, 4, 5 | Long-run bisection and span counting return the true run length. |
| ENG-TZ-1, 2 | An instant counts on the same day and hour whatever offset it was reported in. |
| CAT-1 to 7 | 33 criteria of 11 tiers, increasing thresholds and rewards, no overflow, unique names, every criteria fed. |
| CAT-BADGE-1, 2 | Tier markers are distinct and fit the art. |
| KEY-1, 2, 10 | Keys determine their fields and families never collide. |
| KEY-7 | An activity derived from another is never taken for it. |
| KEY-8, 9 | A vulnerability has one key, whatever its project is called. |
| KEY-3, 4, 6 | Producers agree on every branch name; keys are unique while no ref revisits a SHA. |
| AUTH-1, 2, 3 | Credited commits never exceed the push; no email, no credit. |
| GRAPH-1, 2, 3, 4 | A finished graph walk returns exactly `before..after`, each step visits a new commit, and generations order commits. |
| NEWEST-1 | An answered newest-commits listing has one possible order. |
| HEAP-1, 2, 3, 4 | The max-heap keeps its order, and sifting only permutes items. |
| HOOK-TIME-1, 2 | Actions are dated within an hour of delivery; fast merges took at most an hour. |
| HOOK-DISC-1 | A discussion counts when fully resolved, for its last resolver. |
| HOOK-MILE-1, 2 | A closed milestone is credited to its latest closer, and to nobody only when no close is listed. |
| QUEUE-1, 2 | The queue loses nothing, including activity accepted while it shuts down. |
| REC-1, 2 | A pass reaches back over the look-back and the last success; on-time passes overlap. |
| REC-3 | A fatal failure holds the watermark. |
| REC-5, 6 | The events `after` date covers the window in any server time zone. |
| REC-4 | A skipped project phase is retried from where it stopped. |
| BACK-1, 2 | The resume watermark skips only finished projects and never regresses. |
| BACK-3, 4 | Events are counted exactly from `BACKFILL_SINCE` on. |
| PIPE-1, 2, 3, 4 | The resumed history scan is exact; backfill and lookup agree, with or without `BACKFILL_SINCE`. |
| LEASE-1, 2, 3 | Only expired claims are taken, and each holder stops before its claim can be. |
| LEASE-5 | A failing lease insert is reported, not waited out. |
| DB-CASCADE-1, 2 | Removing a definition removes its awards and no others, on every database. |
| AWARD-1, 2, 3, 4 | A successful pass leaves GitLab holding each top tier once, without overwriting concurrent writes. |
| EXCL-1, 2 | Opt-out wins; opting out or back in leaves the row coherent. |
| EXCL-3 | A check never overwrites a concurrent opt-out. |
| RANK-1, 2, 3 | Rank order is total, list position equals rank, `tierReached` is the highest tier reached. |
| CACHE-1, 2 | The identity cache stays bounded and serves nothing past its TTL. |
| REDIR-1 | An accepted `return_to` path stays on this origin. |
