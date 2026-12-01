package metrics

import (
	"sync/atomic"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

//nolint:gochecknoglobals // package-level metrics
var (
	registry = prometheus.NewRegistry()

	buildInfo = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "build_info",
		Help:      "Always 1, labelled with the running build's version.",
	}, []string{"version", "goversion"})

	readySource atomic.Pointer[func() bool]

	ready = prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "ready",
		Help:      "1 once bootstrap has finished and the server is serving, 0 before.",
	}, func() float64 {
		source := readySource.Load()
		if source == nil || !(*source)() {
			return 0
		}

		return 1
	})

	webhooksLive = prometheus.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "webhooks_live",
		Help:      "1 once a webhook sweep has succeeded since the process started, 0 before.",
	})

	httpRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Subsystem: "http",
		Name:      "requests_total",
		Help:      "HTTP requests served, by route, method, and status code.",
	}, []string{"route", "method", "code"})

	httpDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace,
		Subsystem: "http",
		Name:      "request_duration_seconds",
		Help:      "Time to serve an HTTP request, by route.",
		Buckets:   prometheus.DefBuckets,
	}, []string{"route"})

	webhookDeliveries = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Subsystem: "webhook",
		Name:      "deliveries_total",
		Help:      "GitLab webhook deliveries received, by event type and result.",
	}, []string{"event_type", resultLabel})

	queueActivities = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Subsystem: queueSubsystem,
		Name:      "activities_total",
		Help:      "Activities through the webhook queue, by outcome: accepted, rejected, processed, or failed (dropped after every retry).",
	}, []string{"outcome"})

	queueSource atomic.Pointer[queueGauges]

	queuePending = prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Namespace: namespace,
		Subsystem: queueSubsystem,
		Name:      "pending",
		Help:      "Activities accepted and waiting to be evaluated.",
	}, func() float64 {
		source := queueSource.Load()
		if source == nil {
			return 0
		}

		return float64(source.pending())
	})

	queueCapacity = prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Namespace: namespace,
		Subsystem: queueSubsystem,
		Name:      "capacity",
		Help:      "Activities the queue can hold before deliveries are refused.",
	}, func() float64 {
		source := queueSource.Load()
		if source == nil {
			return 0
		}

		return float64(source.capacity)
	})

	queueEvaluation = prometheus.NewHistogram(prometheus.HistogramOpts{
		Namespace: namespace,
		Subsystem: queueSubsystem,
		Name:      "evaluation_duration_seconds",
		Help:      "Time to evaluate one queued activity, retries included.",
		Buckets:   []float64{.001, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10},
	})

	engineEvents = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Subsystem: "engine",
		Name:      "events_total",
		Help:      "Activities the achievement engine evaluated, by outcome: counted, duplicate, untracked, or excluded.",
	}, []string{"outcome"})

	engineTiers = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace: namespace,
		Subsystem: "engine",
		Name:      "tiers_awarded_total",
		Help:      "Achievement tiers newly earned.",
	})

	awardDeliveries = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Subsystem: "awards",
		Name:      "deliveries_total",
		Help:      "Award changes pushed to GitLab, by result: confirmed, adopted, superseded, or failed.",
	}, []string{resultLabel})

	jobRuns = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Subsystem: jobSubsystem,
		Name:      "runs_total",
		Help:      "Background job runs, by task and result.",
	}, []string{taskLabel, resultLabel})

	jobDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace,
		Subsystem: jobSubsystem,
		Name:      "duration_seconds",
		Help:      "Time a background job run took, by task.",
		Buckets:   []float64{1, 5, 15, 30, 60, 300, 900, 1800, 3600, 7200, 21600},
	}, []string{taskLabel})

	jobLastSuccess = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Subsystem: jobSubsystem,
		Name:      "last_success_timestamp_seconds",
		Help:      "Unix time the job last finished successfully, or was scheduled if it has not yet. Alert on time() minus this.",
	}, []string{taskLabel})

	gitlabRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Subsystem: "gitlab",
		Name:      "requests_total",
		Help:      "Requests made to GitLab, by client (read, write, verify), method, and status code; code is \"error\" when no response came back.",
	}, []string{"client", "method", "code"})

	gitlabDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace,
		Subsystem: "gitlab",
		Name:      "request_duration_seconds",
		Help:      "Time GitLab took to answer one request, by client.",
		Buckets:   prometheus.DefBuckets,
	}, []string{"client"})
)

//nolint:gochecknoinits // registers the package-level collectors once
func init() {
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		buildInfo,
		ready,
		webhooksLive,
		httpRequests,
		httpDuration,
		webhookDeliveries,
		queueActivities,
		queuePending,
		queueCapacity,
		queueEvaluation,
		engineEvents,
		engineTiers,
		awardDeliveries,
		jobRuns,
		jobDuration,
		jobLastSuccess,
		gitlabRequests,
		gitlabDuration,
	)
}
