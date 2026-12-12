package eventsapi

import (
	"context"
	"fmt"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// CommitAuthorship counts the commits of a push authored by its pusher,
// satisfied by *Counter.
type CommitAuthorship interface {
	Authored(ctx context.Context, push *Push) (int64, error)
}

// ProjectScoped is a CommitAuthorship that can be narrowed to the pushes of
// one project, satisfied by *Counter.
type ProjectScoped interface {
	ForProject(projectID int64, since time.Time) CommitAuthorship
}

// ForProject narrows counter to the pushes of projectID when it supports
// it, and returns it unchanged otherwise.
func ForProject(counter CommitAuthorship, projectID int64, since time.Time) CommitAuthorship {
	if scoped, ok := counter.(ProjectScoped); ok {
		return scoped.ForProject(projectID, since)
	}

	return counter
}

// AuthoredCommits credits a branch push event's author with the commits of
// the push they authored. Other events, and a nil counter, yield nothing.
func AuthoredCommits(ctx context.Context, counter CommitAuthorship, event *gitlab.ProjectEvent) ([]activity.Event, error) {
	if counter == nil || !CreditsCommits(event) {
		return nil, nil
	}

	authored, err := counter.Authored(ctx, &Push{
		ProjectID: event.ProjectID,
		PusherID:  event.AuthorID,
		Before:    event.PushData.CommitFrom,
		After:     event.PushData.CommitTo,
		Total:     event.PushData.CommitCount,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to count the commits user %d authored in a push: %w", event.AuthorID, err)
	}

	if authored == 0 {
		return nil, nil
	}

	base := eventBase(event)
	base.DedupKey = pushDedupKey(event)

	return []activity.Event{activityFrom(&base, activity.KindCommit, authored)}, nil
}

// ActorFilter decides whether a user's activity is left out, satisfied by
// *engine.Engine.
type ActorFilter interface {
	Excludes(ctx context.Context, gitlabUserID int64, username string) (bool, error)
}

// IncludedAuthoredCommits is AuthoredCommits for pushers actors does not
// exclude. A nil actors excludes no one.
func IncludedAuthoredCommits(ctx context.Context, counter CommitAuthorship, actors ActorFilter, event *gitlab.ProjectEvent) ([]activity.Event, error) {
	if counter == nil || !CreditsCommits(event) {
		return nil, nil
	}

	if actors != nil {
		excluded, err := actors.Excludes(ctx, event.AuthorID, EventAuthorUsername(event))
		if err != nil {
			return nil, fmt.Errorf("failed to check whether pusher %d is excluded: %w", event.AuthorID, err)
		}

		if excluded {
			return nil, nil
		}
	}

	return AuthoredCommits(ctx, counter, event)
}

// CreditsCommits reports whether the event is a branch push with commits,
// the only events AuthoredCommits credits.
func CreditsCommits(event *gitlab.ProjectEvent) bool {
	return event != nil && event.AuthorID != 0 &&
		event.PushData.RefType == refTypeBranch && event.PushData.CommitCount > 0
}
