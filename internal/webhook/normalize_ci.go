package webhook

import (
	"fmt"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// normalizeCI handles the pipeline, job and deployment event types.
func normalizeCI(event any, receivedAt time.Time) []activity.Event {
	switch payload := event.(type) {
	case *gitlab.PipelineEvent:
		return normalizePipeline(payload, receivedAt)
	case *gitlab.JobEvent:
		return normalizeJob(payload, receivedAt)
	case *gitlab.DeploymentEvent:
		return normalizeDeployment(payload, receivedAt)
	}

	return nil
}

// normalizePipeline derives the activities a pipeline represents: the run,
// plus its outcome when it succeeded or failed. The run is keyed on the
// pipeline ID, matching the backfill, and each outcome is keyed separately,
// so a pipeline retried from failure to success counts both.
func normalizePipeline(event *gitlab.PipelineEvent, receivedAt time.Time) []activity.Event {
	if event == nil || event.User == nil || event.User.ID == 0 {
		return nil
	}

	attrs := event.ObjectAttributes

	base := activity.Event{
		OccurredAt:     parseEventTime(attrs.CreatedAt, receivedAt),
		DedupKey:       fmt.Sprintf("pipeline:%d", attrs.ID),
		ActorUsername:  event.User.Username,
		ActorAvatarURL: event.User.AvatarURL,
		ActorID:        event.User.ID,
		ProjectID:      event.Project.ID,
	}

	activities := []activity.Event{activityFrom(&base, activity.KindPipelineRun, 1)}

	switch gitlab.BuildStateValue(attrs.Status) {
	case gitlab.Success:
		activities = append(activities, activityFrom(&base, activity.KindPipelineSucceeded, 1))
	case gitlab.Failed:
		activities = append(activities, activityFrom(&base, activity.KindPipelineFailed, 1))
	default:
	}

	return activities
}

// pipelinePassed reports whether a pipeline hook is a successful pipeline
// with a user, project and ref.
func pipelinePassed(event *gitlab.PipelineEvent) bool {
	return event != nil && event.User != nil && event.User.ID != 0 && event.Project.ID != 0 &&
		event.ObjectAttributes.Ref != "" && gitlab.BuildStateValue(event.ObjectAttributes.Status) == gitlab.Success
}

// normalizePipelineFix reports a successful pipeline as having fixed the
// build when previous is a failure, keyed as eventsapi.NormalizePipelineFix
// keys it.
func normalizePipelineFix(event *gitlab.PipelineEvent, previous gitlab.BuildStateValue, receivedAt time.Time) []activity.Event {
	if previous != gitlab.Failed || !pipelinePassed(event) {
		return nil
	}

	base := activity.Event{
		OccurredAt:     parseEventTime(event.ObjectAttributes.CreatedAt, receivedAt),
		DedupKey:       fmt.Sprintf("pipeline:%d", event.ObjectAttributes.ID),
		ActorUsername:  event.User.Username,
		ActorAvatarURL: event.User.AvatarURL,
		ActorID:        event.User.ID,
		ProjectID:      event.Project.ID,
	}

	return []activity.Event{activityFrom(&base, activity.KindPipelineFixed, 1)}
}

// normalizeJob counts one CI job that ran, keyed on its build ID. Job
// outcomes are not counted.
func normalizeJob(event *gitlab.JobEvent, receivedAt time.Time) []activity.Event {
	if event == nil || event.User == nil || event.User.ID == 0 {
		return nil
	}

	return []activity.Event{{
		OccurredAt:     parseEventTime(jobCreatedAt(event), receivedAt),
		Kind:           activity.KindJobRun,
		DedupKey:       fmt.Sprintf("job:%d", event.BuildID),
		ActorUsername:  event.User.Username,
		ActorAvatarURL: event.User.AvatarURL,
		ActorID:        event.User.ID,
		ProjectID:      event.ProjectID,
		Count:          1,
	}}
}

// jobCreatedAt returns the job's creation time, preferring the RFC 3339
// field.
func jobCreatedAt(event *gitlab.JobEvent) string {
	if event.BuildCreatedAtISO != "" {
		return event.BuildCreatedAtISO
	}

	return event.BuildCreatedAt
}

// normalizeDeployment derives the activities a deployment represents: the
// deployment, plus its success. Failures are not counted.
func normalizeDeployment(event *gitlab.DeploymentEvent, receivedAt time.Time) []activity.Event {
	if event == nil || event.User == nil || event.User.ID == 0 {
		return nil
	}

	base := activity.Event{
		OccurredAt:     parseEventTime(event.StatusChangedAt, receivedAt),
		DedupKey:       fmt.Sprintf("deployment:%d", event.DeploymentID),
		ActorUsername:  event.User.Username,
		ActorAvatarURL: event.User.AvatarURL,
		ActorID:        event.User.ID,
		ProjectID:      event.Project.ID,
	}

	activities := []activity.Event{activityFrom(&base, activity.KindDeployment, 1)}

	switch gitlab.DeploymentStatusValue(event.Status) {
	case gitlab.DeploymentStatusSuccess:
		activities = append(activities, activityFrom(&base, activity.KindDeploymentSucceeded, 1))
	default:
	}

	return activities
}

// normalizeEmoji counts a reaction added by a user.
func normalizeEmoji(event *gitlab.EmojiEvent, receivedAt time.Time) []activity.Event {
	if event == nil || event.User.ID == 0 {
		return nil
	}

	attrs := event.ObjectAttributes

	action := event.EventType
	if action == "" {
		action = attrs.Action
	}

	if action != emojiActionAward {
		return nil
	}

	return []activity.Event{{
		OccurredAt:     parseEventTime(attrs.CreatedAt, receivedAt),
		Kind:           activity.KindEmojiAwarded,
		DedupKey:       fmt.Sprintf("emoji:%d", attrs.ID),
		ActorUsername:  event.User.Username,
		ActorAvatarURL: event.User.AvatarURL,
		ActorID:        event.User.ID,
		ProjectID:      event.ProjectID,
		Count:          1,
	}}
}

// normalizeWikiPage counts a wiki page created by a user. The activity is
// keyed on the project path and slug, and carries no project ID.
func normalizeWikiPage(event *gitlab.WikiPageEvent, receivedAt time.Time) []activity.Event {
	if event == nil || event.User == nil || event.User.ID == 0 {
		return nil
	}

	attrs := event.ObjectAttributes

	if attrs.Action != wikiActionCreate || attrs.Slug == "" {
		return nil
	}

	return []activity.Event{{
		OccurredAt:     receivedAt,
		Kind:           activity.KindWikiPageCreated,
		DedupKey:       fmt.Sprintf("wiki_page:%s:%s", event.Project.PathWithNamespace, attrs.Slug),
		ActorUsername:  event.User.Username,
		ActorAvatarURL: event.User.AvatarURL,
		ActorID:        event.User.ID,
		Count:          1,
	}}
}

// releaseCreated reports whether a release hook is a release being
// created, with a project and tag.
func releaseCreated(event *gitlab.ReleaseEvent) bool {
	return event != nil && event.Action == releaseActionCreate && event.Project.ID != 0 && event.Tag != ""
}

// normalizeRelease credits a release to its author, read from the releases
// API. The key matches eventsapi.NormalizeRelease's.
func normalizeRelease(event *gitlab.ReleaseEvent, release *gitlab.Release, receivedAt time.Time) []activity.Event {
	if release == nil || release.Author.ID == 0 {
		return nil
	}

	occurredAt := receivedAt
	if release.CreatedAt != nil {
		occurredAt = *release.CreatedAt
	}

	return []activity.Event{{
		OccurredAt:     occurredAt,
		Kind:           activity.KindReleasePublished,
		DedupKey:       fmt.Sprintf("release:%d:%s", event.Project.ID, event.Tag),
		ActorUsername:  release.Author.Username,
		ActorAvatarURL: release.Author.AvatarURL,
		ActorID:        release.Author.ID,
		ProjectID:      event.Project.ID,
		Count:          1,
	}}
}
