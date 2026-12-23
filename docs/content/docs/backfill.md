---
title: Historical backfill
description: "Award achievements for work done before the bot existed: how the one-shot backfill replays each project's history through the achievement engine."
weight: 120
---

Before the bot existed, people were already working. The backfill walks that history once and awards for it, so a mature instance does not start everybody at zero.

It reads every group-owned project the read token can see, listed in ascending project ID order and walked `BACKFILL_CONCURRENCY` at a time, 4 by default, and replays each one's history through the same achievement engine live webhook events feed. Historical and live activity are judged by identical rules rather than by two implementations that drift apart.

## What it reads

Per project:

- **The Events API** (`GET /projects/:id/events`) for pushes, branch and tag creation, merge requests opened, merged, approved and closed, issues opened and closed, project milestones closed, comments, including which of them were left on a merge request's diff, and wiki pages created. The [Audit Events API](https://docs.gitlab.com/api/audit_events/) would be richer, but it is Premium/Ultimate only, so a Free/CE-compatible backfill cannot rely on it.
- **The commits API**, because the Events API gives a push's commit count but not who authored them: one request per push at first, then, once that has cost as much as listing the project's commits would, one listing whose history settles the rest of its pushes. See [Counting commits]({{< relref "/docs/achievements#counting-commits" >}}).
- **The GraphQL pipelines listing**, because pipelines do not appear in the Events API at all. It is read through GraphQL rather than the REST Pipelines API because only GraphQL names the user who triggered each pipeline in the listing itself, so a page of 100 pipelines costs one request instead of 101.
- **The releases API**, the only place releases and their authors are recorded.
- **The merge requests API** for merged merge requests. The Events API reports a merge as the merger's, without saying whose work it was, so this is where merge requests landing for their authors come from.

Between them that covers most of the catalog, including the engagement criteria: every dated activity also records the day it happened on, which is what streaks and the night owl and early bird criteria are derived from.

Seven criteria have no Events API equivalent at all (deployments, jobs, emoji, discussion resolutions, fast merges, incidents closed, vulnerabilities resolved). Those only ever advance from live deliveries, so they start at zero on a freshly bootstrapped instance however long it has existed.

## How it behaves

**It resumes.** Progress is persisted as it goes: the project ID up to which every project is finished, the finished projects above it, and for each project in flight its phase (events, pipelines, merge requests, releases), event date cursor and last processed pipeline. An interrupted walk picks up near where it stopped. Re-walked activity is deduplicated by the engine, so a coarse cursor costs a few repeated reads and never a double-counted commit. A completion watermark records when history was walked end to end, which is what tells the app the cold start is over.

**It goes slowly on purpose.** This is the heaviest read workload the app ever runs against an instance it does not own, and it has no deadline. Requests are capped at `BACKFILL_RATE`, 5 per second by default, on a client of its own so a readiness probe never queues behind the walk. The projects walked at once share that cap, so walking several adds no load beyond it: it lets the walk reach the cap when a request takes GitLab longer to answer than the cap leaves between two. 429 and 5xx responses are retried using GitLab's own `Retry-After`. A project the read token cannot see is skipped rather than fatal, and projects in personal namespaces are skipped to match [what the webhooks cover]({{< relref "/docs/webhooks#two-things-to-know-before-you-deploy" >}}).

**It writes in batches.** Each project's activity is evaluated about 100 records at a time, in one database transaction per batch. A batch that fails is rolled back and its activities are evaluated one by one, so one bad record does not lose the others. The cursor only moves past what was committed.

**You can bound it.** `BACKFILL_SINCE` caps how far back the walk reaches, as a date (`2024-01-01`) or a duration (`720h`). It is passed to GitLab as a server-side filter, so a narrower window means proportionally fewer requests rather than fetching everything and throwing most of it away. Unset walks the full history.

## The gap, and how it closes

The walk stops at the moment the process started, before any hook was registered, so it does not spend requests re-reading a window live ingestion already covers. That ceiling is about request budget, not correctness: both paths derive the [same deduplication key]({{< relref "/docs/reconciliation#deduplication" >}}) for the same activity, so anything either has counted is discarded whichever one sees it again.

There is a real gap, though, and it is the time until the first registration sweep finishes. Hooks start delivering as the sweep reaches them, not all at once when the process starts, so activity between startup and a given hook's registration is seen by neither path at the time. The [daily reconciliation]({{< relref "/docs/reconciliation" >}}) closes it on its first pass that starts after the sweep has finished, which on a Free instance whose sweep outlasts the reconciliation's few-minute startup delay is the second one. The server logs the window's width as `uncovered_window` when the first sweep to succeed finishes (`live ingestion active`): seconds on a paid instance, however long a full project sweep takes on a Free one.

## Running it

By default (`BACKFILL=auto`) the serving process runs the walk once in the background after bootstrap. It never blocks startup, a restart resumes an interrupted walk, and a finished one is never repeated.

On instances big enough that the cold start deserves its own job, set `BACKFILL=off` on the deployment and run it explicitly:

```bash
gitlab-achievements backfill
```

Same flags and environment as the server. It runs bootstrap first, so it does not need the server to have started. Add `BACKFILL=force` to walk an instance whose previous walk already finished, which exists for recovering from a walk that ran against a broken catalog rather than for steady state. It is also how criteria added in an upgrade get their history: everything the earlier walk counted is skipped again, while what only the new criteria read is counted for the first time.

Awards the walk records are pushed to GitLab as soon as it finishes, instead of waiting for the hourly award reconciliation to notice them.

Each deployment guide has the target-specific version: a [Kubernetes Job]({{< relref "/docs/deployment/kubernetes#running-the-backfill-as-a-job" >}}), a [compose run]({{< relref "/docs/deployment/docker-compose#running-the-backfill-separately" >}}), a [systemd-run unit]({{< relref "/docs/deployment/bare-binary#running-the-backfill-separately" >}}).
