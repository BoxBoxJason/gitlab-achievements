// Package metrics exposes the app's operational metrics in the Prometheus
// text format.
//
// Metrics are package-level and registered on a private registry. Label
// values are drawn from small, fixed sets.
package metrics

import (
	"context"
	"net/http"
	"runtime"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// namespace prefixes every metric this app exports.
const namespace = "gitlab_achievements"

// Webhook delivery results, as reported on webhookDeliveries.
const (
	// DeliveryAccepted is a delivery whose activity was queued.
	DeliveryAccepted = "accepted"
	// DeliveryIgnored is a delivery that carried nothing this app counts:
	// an event type it does not track, or one with no countable activity.
	DeliveryIgnored = "ignored"
	// DeliveryUnparsable is a delivery that could not be read or parsed.
	DeliveryUnparsable = "unparsable"
	// DeliveryUnauthorized is a delivery with a missing or wrong token.
	DeliveryUnauthorized = "unauthorized"
	// DeliveryRejected is a delivery refused with a 503 because the queue
	// was full or shutting down.
	DeliveryRejected = "rejected"
)

// Queue outcomes, as reported on queueActivities.
const (
	// QueueAccepted is an activity taken into the queue.
	QueueAccepted = "accepted"
	// QueueRejected is an activity refused because the queue was full or
	// shutting down.
	QueueRejected = "rejected"
	// QueueProcessed is an activity the engine evaluated.
	QueueProcessed = "processed"
	// QueueFailed is an activity dropped after every retry failed.
	QueueFailed = "failed"
)

// Subsystems and labels shared by several metrics.
const (
	queueSubsystem = "queue"
	jobSubsystem   = "job"
	resultLabel    = "result"

	// taskLabel names the background job of a job_* series. "job" would
	// clash with the target label Prometheus attaches on scrape.
	taskLabel = "task"
)

// Job results, as reported on jobRuns.
const (
	jobSuccess = "success"
	jobFailure = "failure"
)

// Handler serves every registered metric in the Prometheus text format.
func Handler() http.Handler {
	return promhttp.HandlerFor(registry, promhttp.HandlerOpts{Registry: registry})
}

// SetBuildInfo records the running build's version.
func SetBuildInfo(version string) {
	buildInfo.WithLabelValues(version, runtime.Version()).Set(1)
}

// TrackReadiness makes the ready gauge read isReady at scrape time. A later
// call replaces the earlier source.
func TrackReadiness(isReady func() bool) {
	readySource.Store(&isReady)
}

// SetWebhooksLive records that a webhook sweep has succeeded since the
// process started.
func SetWebhooksLive() {
	webhooksLive.Set(1)
}

// WebhookDelivery counts one webhook delivery. eventType must be one the app
// subscribes to, or "other".
func WebhookDelivery(eventType, result string) {
	webhookDeliveries.WithLabelValues(eventType, result).Inc()
}

// TrackQueue makes the queue gauges read the queue's pending count and
// capacity at scrape time. A later call replaces the earlier source.
func TrackQueue(pending func() int, capacity int) {
	queueSource.Store(&queueGauges{pending: pending, capacity: capacity})
}

// queueGauges is the queue the pending and capacity gauges read from.
type queueGauges struct {
	pending  func() int
	capacity int
}

// QueueActivities counts n activities reaching outcome, one of the Queue
// constants, in the webhook queue.
func QueueActivities(outcome string, n int) {
	queueActivities.WithLabelValues(outcome).Add(float64(n))
}

// QueueEvaluation records how long one activity took to evaluate.
func QueueEvaluation(elapsed time.Duration) {
	queueEvaluation.Observe(elapsed.Seconds())
}

// EngineEvent counts one activity evaluated by the engine, by outcome:
// "counted", "duplicate", "untracked" or "excluded".
func EngineEvent(outcome string) {
	engineEvents.WithLabelValues(outcome).Inc()
}

// TiersAwarded counts tiers newly earned.
func TiersAwarded(n int) {
	engineTiers.Add(float64(n))
}

// AwardDeliveries counts the outcome of one award reconciliation pass.
func AwardDeliveries(confirmed, adopted, superseded, failed int) {
	awardDeliveries.WithLabelValues("confirmed").Add(float64(confirmed))
	awardDeliveries.WithLabelValues("adopted").Add(float64(adopted))
	awardDeliveries.WithLabelValues("superseded").Add(float64(superseded))
	awardDeliveries.WithLabelValues("failed").Add(float64(failed))
}

// Job wraps task so every run is counted and timed under name, and its last
// success recorded. The last-success gauge is seeded with the time Job is
// called. Runs that fail after ctx was cancelled are not recorded.
func Job(name string, task func(context.Context) error) func(context.Context) error {
	jobLastSuccess.WithLabelValues(name).SetToCurrentTime()

	return func(ctx context.Context) error {
		start := time.Now()

		err := task(ctx)
		if err != nil && ctx.Err() != nil {
			return err
		}

		jobDuration.WithLabelValues(name).Observe(time.Since(start).Seconds())

		if err != nil {
			jobRuns.WithLabelValues(name, jobFailure).Inc()

			return err
		}

		jobRuns.WithLabelValues(name, jobSuccess).Inc()
		jobLastSuccess.WithLabelValues(name).SetToCurrentTime()

		return nil
	}
}

// statusCode renders an HTTP status as a label value.
func statusCode(code int) string {
	return strconv.Itoa(code)
}
