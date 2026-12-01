package eventsapi

import (
	"fmt"
	"strings"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// NormalizePipeline translates one pipeline into the activities it
// represents: the run, plus its outcome when it succeeded or failed.
// Pipelines without a triggering user are dropped.
func NormalizePipeline(pipeline *gitlab.Pipeline) []activity.Event {
	base, ok := pipelineBase(pipeline)
	if !ok {
		return nil
	}

	activities := []activity.Event{activityFrom(&base, activity.KindPipelineRun, 1)}

	switch gitlab.BuildStateValue(pipeline.Status) {
	case gitlab.Success:
		activities = append(activities, activityFrom(&base, activity.KindPipelineSucceeded, 1))
	case gitlab.Failed:
		activities = append(activities, activityFrom(&base, activity.KindPipelineFailed, 1))
	default:
	}

	return activities
}

// actionCreated is the action_name of a created wiki page.
const actionCreated = "created"

// NormalizeWikiPageEvent counts a wiki page created by a user, from a
// project event whose project lives at projectPath. The activity is keyed on
// the project path and slug and tied to no project, like the webhook path.
func NormalizeWikiPageEvent(event *gitlab.ProjectEvent, projectPath string) []activity.Event {
	if event == nil || event.AuthorID == 0 || projectPath == "" || event.WikiPage == nil || event.WikiPage.Slug == "" {
		return nil
	}

	folded := strings.ToLower(strings.ReplaceAll(event.TargetType, "_", ""))
	if !strings.HasPrefix(folded, "wikipage") || !strings.EqualFold(event.ActionName, actionCreated) {
		return nil
	}

	return []activity.Event{{
		OccurredAt:     ParseEventTime(event.CreatedAt),
		Kind:           activity.KindWikiPageCreated,
		DedupKey:       fmt.Sprintf("wiki_page:%s:%s", projectPath, event.WikiPage.Slug),
		ActorUsername:  eventAuthorUsername(event),
		ActorAvatarURL: event.Author.AvatarURL,
		ActorID:        event.AuthorID,
		Count:          1,
	}}
}

// NormalizeMergedMergeRequest credits a merged merge request to its author.
// A merge request that is not merged or has no author yields nothing.
func NormalizeMergedMergeRequest(merged *gitlab.BasicMergeRequest) []activity.Event {
	if merged == nil || merged.MergedAt == nil || merged.Author == nil || merged.Author.ID == 0 {
		return nil
	}

	return []activity.Event{{
		OccurredAt:     *merged.MergedAt,
		Kind:           activity.KindMergeRequestLanded,
		DedupKey:       fmt.Sprintf("merge_request:%d:landed", merged.ID),
		ActorUsername:  merged.Author.Username,
		ActorAvatarURL: merged.Author.AvatarURL,
		ActorID:        merged.Author.ID,
		ProjectID:      merged.ProjectID,
		Count:          1,
	}}
}

// NormalizeRelease credits a release to its author, keyed on project and
// tag and dated by its creation time.
func NormalizeRelease(projectID int64, release *gitlab.Release) []activity.Event {
	if release == nil || release.Author.ID == 0 || release.TagName == "" {
		return nil
	}

	return []activity.Event{{
		OccurredAt:     TimeOrZero(release.CreatedAt),
		Kind:           activity.KindReleasePublished,
		DedupKey:       fmt.Sprintf("release:%d:%s", projectID, release.TagName),
		ActorUsername:  release.Author.Username,
		ActorAvatarURL: release.Author.AvatarURL,
		ActorID:        release.Author.ID,
		ProjectID:      projectID,
		Count:          1,
	}}
}

// NormalizePipelineFix reports a successful pipeline as having fixed the
// build when previous, the outcome of the preceding pipeline on the same
// ref, is a failure.
func NormalizePipelineFix(pipeline *gitlab.Pipeline, previous gitlab.BuildStateValue) []activity.Event {
	if previous != gitlab.Failed || pipeline == nil || gitlab.BuildStateValue(pipeline.Status) != gitlab.Success {
		return nil
	}

	base, ok := pipelineBase(pipeline)
	if !ok {
		return nil
	}

	return []activity.Event{activityFrom(&base, activity.KindPipelineFixed, 1)}
}

// pipelineBase returns the fields every activity of a pipeline shares,
// reporting false for a pipeline without a triggering user.
func pipelineBase(pipeline *gitlab.Pipeline) (activity.Event, bool) {
	if pipeline == nil || pipeline.User == nil || pipeline.User.ID == 0 {
		return activity.Event{}, false
	}

	return activity.Event{
		OccurredAt:     TimeOrZero(pipeline.CreatedAt),
		DedupKey:       fmt.Sprintf("pipeline:%d", pipeline.ID),
		ActorUsername:  pipeline.User.Username,
		ActorAvatarURL: pipeline.User.AvatarURL,
		ActorID:        pipeline.User.ID,
		ProjectID:      pipeline.ProjectID,
	}, true
}

// ParseEventTime parses an RFC 3339 event timestamp, keeping its offset.
// An unparsable value yields the zero time.
func ParseEventTime(raw string) time.Time {
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}
	}

	return parsed
}

// TimeOrZero dereferences an optional timestamp, keeping its offset.
func TimeOrZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}

	return *t
}
