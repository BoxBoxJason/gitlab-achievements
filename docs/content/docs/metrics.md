---
title: Metrics
description: "Prometheus metrics exported by GitLab Achievements on a dedicated listener: readiness, webhook deliveries, awards, GitLab requests and job runs."
weight: 50
---

The server exports Prometheus metrics at `/metrics` on a listener of its own, `METRICS_ADDR` (`:9464` by default). It is kept off `LISTEN_ADDR` on purpose: that port is what an ingress exposes to GitLab and to browsers, and metrics are for the cluster only. Set `METRICS_ADDR=off` to serve none.

The listener starts before bootstrap, so a start held up by the database or by GitLab is visible from the beginning: `gitlab_achievements_ready` reads `0` until bootstrap finishes. Webhook registration runs in the background after that and never holds readiness back, so `gitlab_achievements_webhooks_live` says separately whether it has succeeded yet.

The one-shot subcommands (`backfill`, `reconcile`, `uninstall`) serve no metrics. They exit when they are done, and their result is in their exit code and logs.

On Kubernetes the chart exposes the port as `metrics` on a ClusterIP Service of its own, `<release>-metrics`, so publishing the app with a `LoadBalancer` or `NodePort` Service never publishes the metrics with it. It can also create a `ServiceMonitor` for the Prometheus Operator:

```yaml
metrics:
  enabled: true
  port: 9464
  serviceMonitor:
    enabled: true
    labels:
      release: kube-prometheus-stack
```

## What is exported

Every metric is prefixed `gitlab_achievements_`. Label values come from fixed sets only: no path, username, or project ID ever becomes a label, so the number of series does not grow with the instance or with hostile traffic.

| Metric | Type | Labels | What it says |
| --- | --- | --- | --- |
| `build_info` | gauge | `version`, `goversion` | Always 1; which build is running |
| `ready` | gauge | | 1 once bootstrap has finished and the server is serving |
| `webhooks_live` | gauge | | 1 once a webhook sweep has succeeded since the process started. A Ready server reading `0` only receives deliveries from hooks an earlier run registered, none on a first install: its first sweep is still running, or every sweep so far has failed |
| `http_requests_total` | counter | `route`, `method`, `code` | Requests served. `route` is the matched pattern (`/webhooks/gitlab`, `/api/v1/`, `/oauth/`, `/healthz`, `/readyz`) or `unmatched` |
| `http_request_duration_seconds` | histogram | `route` | Time to serve a request |
| `webhook_deliveries_total` | counter | `event_type`, `result` | GitLab deliveries by result: `accepted`, `ignored`, `unparsable`, `unauthorized`, `rejected`. Event types the app does not subscribe to are reported as `other` |
| `queue_activities_total` | counter | `outcome` | Activities through the webhook queue: `accepted`, `rejected` (queue full or shutting down), `processed`, `failed` (dropped after every retry) |
| `queue_pending` | gauge | | Activities waiting to be evaluated |
| `queue_capacity` | gauge | | How many the queue holds before deliveries are refused |
| `queue_evaluation_duration_seconds` | histogram | | Time to evaluate one activity, retries included |
| `engine_events_total` | counter | `outcome` | Activities evaluated, from every source (webhooks, backfill, reconciliation): `counted`, `duplicate`, `untracked`, `excluded` (the actor is [left out]({{< relref "/docs/participation" >}})) |
| `engine_tiers_awarded_total` | counter | | Achievement tiers newly earned |
| `awards_deliveries_total` | counter | `result` | Award changes pushed to GitLab: `confirmed`, `adopted`, `superseded`, `failed` |
| `job_runs_total` | counter | `task`, `result` | Background runs by `success` or `failure`. A run cut short by shutdown is not counted |
| `job_duration_seconds` | histogram | `task` | How long a run took |
| `job_last_success_timestamp_seconds` | gauge | `task` | When the job last succeeded, or when it was scheduled if it has not succeeded since the process started, so a job that never succeeds after a restart still goes stale. For `webhook_reconcile` the scheduled time is also the start of the first sweep, which can legitimately run for hours, so gate staleness on `webhooks_live == 1` as the alert below does |
| `gitlab_requests_total` | counter | `client`, `method`, `code` | Requests to GitLab by client (`read`, `write`, `verify`). Each retry counts on its own; `code` is `error` when no response came back |
| `gitlab_request_duration_seconds` | histogram | `client` | Time GitLab took to answer |

The `task` label names the job: `webhook_reconcile` and `achievement_reconcile` (hourly), `activity_reconcile` (`RECONCILE_INTERVAL`), `backfill` and `bot_sweep` (once per start), and `session_prune` (hourly, only with `API_AUTH=gitlab`).

The standard Go runtime (`go_*`) and process (`process_*`) metrics are exported too.

## What to alert on

```yaml
groups:
  - name: gitlab-achievements
    rules:
      # Activity was accepted from GitLab and then lost. The daily
      # reconciliation will usually heal it, but something is wrong.
      - alert: GitLabAchievementsDroppingActivity
        expr: increase(gitlab_achievements_queue_activities_total{outcome="failed"}[15m]) > 0
        labels: { severity: warning }

      # GitLab is being told deliveries failed. Enough of these and it
      # disables the hook.
      - alert: GitLabAchievementsRejectingDeliveries
        expr: increase(gitlab_achievements_webhook_deliveries_total{result="rejected"}[10m]) > 0
        labels: { severity: warning }

      # Someone is hitting the webhook with a wrong token, or a hook was
      # registered with an old secret.
      - alert: GitLabAchievementsUnauthorizedDeliveries
        expr: increase(gitlab_achievements_webhook_deliveries_total{result="unauthorized"}[1h]) > 10
        labels: { severity: info }

      # The server is Ready, but every webhook sweep since it started has
      # failed, so GitLab delivers it nothing. A configuration that can
      # never work (HOOK_SCOPE=group on CE, a WEBHOOK_URL GitLab refuses)
      # looks like this. A first sweep that is merely slow does not fire
      # it: it needs a failed run.
      - alert: GitLabAchievementsNotIngesting
        expr: |
          gitlab_achievements_webhooks_live == 0
            and on(instance) gitlab_achievements_job_runs_total{task="webhook_reconcile",result="failure"} > 0
        labels: { severity: critical }

      # The hourly sweeps re-register lost hooks and push awards. Three
      # missed hours means neither is happening. The webhook sweep only
      # counts once one has succeeded: until then its last success is when
      # it was scheduled, and a first sweep of a large Free/CE instance (or
      # one waiting on another replica's lease) can outlast three hours
      # while working fine. A first sweep that fails is NotIngesting's job.
      - alert: GitLabAchievementsSweepStale
        expr: |
          time() - gitlab_achievements_job_last_success_timestamp_seconds{task="achievement_reconcile"} > 3 * 3600
            or (
              time() - gitlab_achievements_job_last_success_timestamp_seconds{task="webhook_reconcile"} > 3 * 3600
                and on(instance) gitlab_achievements_webhooks_live == 1
            )
        labels: { severity: warning }

      - alert: GitLabAchievementsAwardsFailing
        expr: increase(gitlab_achievements_awards_deliveries_total{result="failed"}[2h]) > 0
        labels: { severity: warning }

      - alert: GitLabAchievementsGitLabErrors
        expr: |
          sum(rate(gitlab_achievements_gitlab_requests_total{code=~"5..|error"}[10m]))
            / sum(rate(gitlab_achievements_gitlab_requests_total[10m])) > 0.1
        labels: { severity: warning }
```
