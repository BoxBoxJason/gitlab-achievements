// Package webhook receives GitLab webhook deliveries and turns them into
// normalized activity.
//
// Deliveries are authenticated, parsed and queued; background workers (see
// Queue) evaluate the activity. Every activity carries a dedup key derived
// from GitLab identifiers, so redeliveries are counted once.
package webhook

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"iter"
	"net/http"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
)

// maxPayloadBytes bounds the size of a delivery body.
const maxPayloadBytes = 10 << 20 // 10 MiB

// subscribedEvents are the event types the app's hooks are registered for.
// A failure to parse one of these is logged at warn level.
//
//nolint:gochecknoglobals // a package-level lookup table, read-only after init
var subscribedEvents = map[gitlab.EventType]bool{
	gitlab.EventTypePush:          true,
	gitlab.EventTypeTagPush:       true,
	gitlab.EventTypeMergeRequest:  true,
	gitlab.EventTypeIssue:         true,
	gitlab.EventConfidentialIssue: true,
	gitlab.EventTypeNote:          true,
	gitlab.EventConfidentialNote:  true,
	gitlab.EventTypePipeline:      true,
	gitlab.EventTypeJob:           true,
	gitlab.EventTypeDeployment:    true,
	gitlab.EventTypeEmoji:         true,
	gitlab.EventTypeWikiPage:      true,
	gitlab.EventTypeRelease:       true,
	gitlab.EventTypeVulnerability: true,
	gitlab.EventTypeMilestone:     true,
}

// dispatcher is what the receiver hands normalized activity to, satisfied
// by *Queue.
type dispatcher interface {
	Enqueue(ctx context.Context, events []activity.Event) error
}

// discussionSource lists a merge request's discussions, satisfied by
// *gitlabclient.ReadClient.
type discussionSource interface {
	ListMergeRequestDiscussions(pid any, mergeRequest int64, opt *gitlab.ListMergeRequestDiscussionsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Discussion, error]
}

// releaseSource reads a release, satisfied by *gitlabclient.ReadClient.
type releaseSource interface {
	GetRelease(pid any, tagName string, options ...gitlab.RequestOptionFunc) (*gitlab.Release, error)
}

// eventSource lists a project's events, satisfied by
// *gitlabclient.ReadClient.
type eventSource interface {
	ListProjectVisibleEvents(pid any, opt *gitlab.ListProjectVisibleEventsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.ProjectEvent, error]
}

// pipelineHistory reports how a ref's previous pipeline ended, satisfied by
// *gitlabclient.ReadClient.
type pipelineHistory interface {
	LastPipelineOutcome(pid any, ref string, beforeID int64, options ...gitlab.RequestOptionFunc) (gitlab.BuildStateValue, error)
}

// commitAuthorship counts the commits of a push authored by its pusher,
// satisfied by *eventsapi.Counter.
type commitAuthorship interface {
	Authored(ctx context.Context, push *eventsapi.Push) (int64, error)
}

// apiFetchTimeout bounds the trip to the API a delivery may cost, well
// inside the time GitLab waits for a hook to answer.
const apiFetchTimeout = 5 * time.Second

// discussionsPerPage is the page size of the merge request discussions fetch.
const discussionsPerPage = 100

// Receiver handles GitLab webhook deliveries.
type Receiver struct {
	queue       dispatcher
	discussions discussionSource
	releases    releaseSource
	events      eventSource
	pipelines   pipelineHistory
	authors     commitAuthorship
	secret      string
}

// ReceiverOption configures optional parts of a Receiver.
type ReceiverOption func(*Receiver)

// WithDiscussions lets the receiver list a merge request's discussions to
// detect resolved threads.
func WithDiscussions(source discussionSource) ReceiverOption {
	return func(r *Receiver) { r.discussions = source }
}

// WithReleases lets the receiver read a release to learn its author.
func WithReleases(source releaseSource) ReceiverOption {
	return func(r *Receiver) { r.releases = source }
}

// WithEvents lets the receiver read a project's events to learn who closed a
// milestone.
func WithEvents(source eventSource) ReceiverOption {
	return func(r *Receiver) { r.events = source }
}

// WithPipelineHistory lets the receiver look up the pipeline before a
// successful one, to detect build fixes.
func WithPipelineHistory(source pipelineHistory) ReceiverOption {
	return func(r *Receiver) { r.pipelines = source }
}

// WithAuthorship lets the receiver credit a push's commits to its pusher,
// for those the pusher authored. Without it, commits are not credited.
func WithAuthorship(counter commitAuthorship) ReceiverOption {
	return func(r *Receiver) { r.authors = counter }
}

// NewReceiver builds a Receiver that authenticates deliveries against
// secret and hands the activity it parses to queue.
func NewReceiver(secret string, queue dispatcher, opts ...ReceiverOption) *Receiver {
	receiver := &Receiver{
		secret: secret,
		queue:  queue,
	}

	for _, opt := range opts {
		opt(receiver)
	}

	return receiver
}

// ServeHTTP authenticates, parses and queues one delivery. It answers 401
// for a bad token, 503 when the queue refuses the activity, and 200
// otherwise, including for unreadable or untracked payloads.
func (r *Receiver) ServeHTTP(resp http.ResponseWriter, req *http.Request) {
	eventType := gitlab.HookEventType(req)
	label := eventTypeLabel(eventType)

	if !r.authenticate(req) {
		metrics.WebhookDelivery(label, metrics.DeliveryUnauthorized)
		http.Error(resp, "invalid token", http.StatusUnauthorized)

		return
	}

	payload, err := io.ReadAll(http.MaxBytesReader(resp, req.Body, maxPayloadBytes))
	if err != nil {
		zap.L().Warn("failed to read webhook payload",
			zap.String("event_type", string(eventType)),
			zap.Error(err),
		)
		metrics.WebhookDelivery(label, metrics.DeliveryUnparsable)

		// Close the connection rather than read the rest of an oversized
		// body.
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			resp.Header().Set("Connection", "close")
		}

		resp.WriteHeader(http.StatusOK)

		return
	}

	events, parsed := r.parse(req.Context(), eventType, payload)
	if len(events) == 0 {
		result := metrics.DeliveryIgnored
		if !parsed && subscribedEvents[eventType] {
			result = metrics.DeliveryUnparsable
		}

		metrics.WebhookDelivery(label, result)
		resp.WriteHeader(http.StatusOK)

		return
	}

	err = r.queue.Enqueue(req.Context(), events)
	if err != nil {
		zap.L().Error("failed to accept webhook delivery",
			zap.String("event_type", string(eventType)),
			zap.Int("activities", len(events)),
			zap.Error(err),
		)
		metrics.WebhookDelivery(label, metrics.DeliveryRejected)
		http.Error(resp, "not accepting deliveries right now", http.StatusServiceUnavailable)

		return
	}

	metrics.WebhookDelivery(label, metrics.DeliveryAccepted)
	resp.WriteHeader(http.StatusOK)
}

// eventTypeLabel returns eventType if subscribed to, "other" otherwise.
func eventTypeLabel(eventType gitlab.EventType) string {
	if subscribedEvents[eventType] {
		return string(eventType)
	}

	return "other"
}

// authenticate compares the delivery's token against the secret in
// constant time.
func (r *Receiver) authenticate(req *http.Request) bool {
	presented := gitlab.HookEventToken(req)

	return subtle.ConstantTimeCompare([]byte(presented), []byte(r.secret)) == 1
}

// parse turns a raw delivery into the activities it represents. The second
// result reports whether the payload parsed.
func (r *Receiver) parse(ctx context.Context, eventType gitlab.EventType, payload []byte) ([]activity.Event, bool) {
	parsed, err := gitlab.ParseWebhook(eventType, payload)
	if err != nil {
		if subscribedEvents[eventType] {
			zap.L().Warn("failed to parse a webhook delivery this app subscribed to",
				zap.String("event_type", string(eventType)),
				zap.Error(err),
			)
		} else {
			zap.L().Debug("ignoring webhook delivery this app does not handle",
				zap.String("event_type", string(eventType)),
				zap.Error(err),
			)
		}

		return nil, false
	}

	now := time.Now()

	return append(normalize(parsed, now), r.lookUp(ctx, parsed, now)...), true
}
