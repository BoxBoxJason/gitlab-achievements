# Invariants

The invariants the code relies on without stating them. Most are proven in [Lean 4](https://lean-lang.org/) about a model of the code, and a Go check runs the code against the model. A few depend on Go's runtime or standard library, and are proven on paper and checked in Go only.

```bash
make proofs        # both of the below
make proofs/lean   # the Lean proofs and the links to them; needs elan (https://github.com/leanprover/elan) and Go
make proofs/go     # the Go checks; needs Go only
```

## Layout

| Path | Holds |
| --- | --- |
| `Proofs/<Domain>/<Topic>.lean` | One topic's model and theorems. |
| `checks/<domain>/<topic>/*_test.go` | The Go check of a topic. Its first line, `//proof:target <package dir>`, names the package it runs in. |
| `checks/<domain>/<topic>/README.md` | Statement and proof of a topic with no Lean model. |
| `gen/` | Writes `Proofs/Catalog/Data.lean` from the catalog and engine. |
| `run.sh` | Runs the Go checks, all or those under the directories given. |
| `check.sh` | Builds the Lean proofs and checks the layout and links. |

Domains: `Engine`, `Catalog`, `Events`, `Webhook`, `Sync` (reconcile, backfill, pipeline history), `Db`, `Bootstrap`, `Exclusion`, `Api`. `Proofs/Engine/DayFlags.lean` is checked in `checks/engine/day-flags/`.

`run.sh` overlays each check into its package with `go test -overlay`, so it can reach unexported code without living next to it. Go ignores directories starting with `_`, so `go test ./...` and the linters never see the checks.

## What a proof covers

A Lean theorem is about its model. A model's Go check runs the code it models on enumerated or random inputs, and fails when the code breaks one of the model's theorems. `check.sh` requires a check for every model. The catalog tables are exempt, as `gen` generates their data from the code. A Go check covers only the inputs it tries.

Assumed, not proven:

- GitLab's API behaves as the code expects (ordering, pagination, filters, listings).
- Database transactions on one user's rows are serialized, and unique indexes hold.
- The standard library and dependencies (AES-GCM, HKDF, `regexp`) are correct.
- Processes sharing a database read the same time, and timers fire on time.

Not modeled: session storage and token renewal, the sealed-token binding, webhook hook registration and cleanup, configuration validation other than look-back over interval, the frontend file server, the Vue frontend and the Helm chart.

## Adding one

1. State it, with a doc comment or line opening `**ID.**`:
   - in the matching `Proofs/<Domain>/<Topic>.lean`, imported in `Proofs.lean`, when it can be proven about a model;
   - in `checks/<domain>/<topic>/README.md`, with its proof, when it depends on Go's runtime or libraries.
2. Add a check in `checks/<domain>/<topic>/`: a `TestProof*` test that runs the code on the inputs that can break the statement. Make sure it fails when the code is broken.
3. Add its row below.
4. Name the ID and its file in the doc comment of the Go symbol it covers.
5. If it turns out not to hold, fix the code and add a regression test, then prove the fixed behaviour.

## Proven

| ID | Invariant | Proof |
| --- | --- | --- |
| ENG-DEDUP-1, 2 | Reprocessing a key changes no counter or award; keys stay processed. | Lean |
| ENG-COUNT-1, 2 | Counters never decrease and equal the weight of the distinct events. | Lean |
| ENG-AWARD-1, 2 | With unchanging definitions, held tiers are exactly the reached ones, each once. | Lean |
| ENG-AWARD-3 | After a sync, every tier a participant has reached is held. | Lean |
| ENG-EXP-1, 2, 3 | Awarding, recomputing and a completed sync leave EXP accurate. | Lean |
| ENG-EXP-4 | A sync repairs what an interrupted one left stale. | Lean |
| ENG-EXP-5 | Removing achievements leaves EXP accurate. | Lean |
| ENG-DAYS-1, 2, 3, 4 | Incremental day counters equal a recomputation, never decrease, one row per date; night-owl and early-bird exclude each other. | Lean |
| ENG-STREAK-1, 2 | Both the incremental and the full computation give the longest run. | Lean |
| ENG-STREAK-3, 4, 5 | Long-run bisection and span counting return the true run length. | Lean |
| ENG-TZ-1, 2 | An instant counts on the same day and hour whatever offset it was reported in. | Lean |
| CAT-1 to 7 | 33 criteria of 11 tiers, increasing thresholds and rewards, no overflow, unique names, every criteria fed. | Lean |
| CAT-BADGE-1, 2 | Tier markers are distinct and fit the art. | Lean |
| KEY-1, 2, 10 | Keys determine their fields and families never collide. | Lean |
| KEY-7 | An activity derived from another is never taken for it. | Lean |
| KEY-8, 9 | A vulnerability has one key, whatever its project is called. | Lean |
| KEY-3, 4, 6 | Producers agree on every branch name; keys are unique while no ref revisits a SHA. | Lean |
| AUTH-1, 2, 3 | Credited commits never exceed the push; no email, no credit. | Lean |
| GRAPH-1, 2, 3, 4 | A finished graph walk returns exactly `before..after`, each step visits a new commit, and generations order commits. | Lean |
| NEWEST-1 | An answered newest-commits listing has one possible order. | Lean |
| HEAP-1, 2, 3, 4 | The max-heap keeps its order, and sifting only permutes items. | Lean |
| HOOK-TIME-1, 2 | Actions are dated within an hour of delivery; fast merges took at most an hour. | [Go](checks/webhook/timestamps/README.md) |
| HOOK-DISC-1 | A discussion counts when fully resolved, for its last resolver. | Lean |
| HOOK-MILE-1, 2 | A closed milestone is credited to its latest closer, and to nobody only when no close is listed. | Lean |
| QUEUE-1, 2 | The queue loses nothing, including activity accepted while it shuts down. | [Go](checks/webhook/queue/README.md) |
| REC-1, 2 | A pass reaches back over the look-back and the last success; on-time passes overlap. | Lean |
| REC-3 | A fatal failure holds the watermark. | Lean |
| REC-5, 6 | The events `after` date covers the window in any server time zone. | Lean |
| REC-4 | A skipped project phase is retried from where it stopped. | Lean |
| BACK-1, 2 | The resume watermark skips only finished projects and never regresses. | Lean |
| BACK-3, 4 | Events are counted exactly from `BACKFILL_SINCE` on. | Lean |
| PIPE-1, 2, 3, 4 | The resumed history scan is exact; backfill and lookup agree, with or without `BACKFILL_SINCE`. | Lean |
| LEASE-1, 2, 3 | Only expired claims are taken, and each holder stops before its claim can be. | [Go](checks/db/lease/README.md) |
| LEASE-5 | A failing lease insert is reported, not waited out. | [Go](checks/db/lease/README.md) |
| DB-CASCADE-1, 2 | Removing a definition removes its awards and no others, on every database. | Lean |
| AWARD-1, 2, 3, 4 | A successful pass leaves GitLab holding each top tier once, without overwriting concurrent writes. | Lean |
| EXCL-1, 2 | Opt-out wins; opting out or back in leaves the row coherent. | Lean |
| EXCL-3 | A check never overwrites a concurrent opt-out. | Lean |
| RANK-1, 2, 3 | Rank order is total, list position equals rank, `tierReached` is the highest tier reached. | Lean |
| CACHE-1, 2 | The identity cache stays bounded and serves nothing past its TTL. | [Go](checks/api/identity-cache/README.md) |
| REDIR-1 | An accepted `return_to` path stays on this origin. | [Go](checks/api/return-to/README.md) |
