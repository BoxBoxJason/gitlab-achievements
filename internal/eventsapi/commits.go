package eventsapi

import (
	"context"
	"fmt"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// CommitAuthorship counts the commits of a push authored by its pusher,
// satisfied by *Counter.
type CommitAuthorship interface {
	Authored(ctx context.Context, push *Push) (int64, error)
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

// CreditsCommits reports whether the event is a branch push with commits,
// the only events AuthoredCommits credits.
func CreditsCommits(event *gitlab.ProjectEvent) bool {
	return event != nil && event.AuthorID != 0 &&
		event.PushData.RefType == refTypeBranch && event.PushData.CommitCount > 0
}
