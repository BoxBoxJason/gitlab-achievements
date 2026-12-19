package webhook

import (
	"context"
	"iter"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
)

// milestoneClosed reports whether a milestone hook is a project milestone
// being closed. GitLab records no event for a group milestone.
func milestoneClosed(event *gitlab.MilestoneWebhookEvent) bool {
	return event != nil && event.Action == actionClose && event.Project.ID != 0 && event.ObjectAttributes.ID != 0
}

// closedMilestone reads the event of the milestone a hook reports closed, to
// credit whoever closed it. Read failures are logged and leave the milestone
// to the reconciliation sync.
func (r *Receiver) closedMilestone(ctx context.Context, event *gitlab.MilestoneWebhookEvent) []activity.Event {
	if r.events == nil || !milestoneClosed(event) {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, apiFetchTimeout)
	defer cancel()

	opts := &gitlab.ListProjectVisibleEventsOptions{
		Action:     new(gitlab.ClosedEventType),
		TargetType: new(gitlab.MilestoneEventTargetType),
		Sort:       new("desc"),
	}

	closed, err := latestEventOf(r.events.ListProjectVisibleEvents(event.Project.ID, opts, gitlab.WithContext(ctx)), event.ObjectAttributes.ID)
	if err != nil {
		zap.L().Warn("failed to read who closed a milestone",
			zap.Int64("project_id", event.Project.ID),
			zap.Int64("milestone_id", event.ObjectAttributes.ID),
			zap.Error(err),
		)

		return nil
	}

	return eventsapi.NormalizeProjectEvent(closed)
}

// latestEventOf returns the most recent event about a target from events,
// listed newest first, or nil when there is none. It reads no further than
// the event it returns.
//
// Proof: HOOK-MILE-1, HOOK-MILE-2 in _proofs/Proofs/Webhook/Milestones.lean.
func latestEventOf(events iter.Seq2[*gitlab.ProjectEvent, error], targetID int64) (*gitlab.ProjectEvent, error) {
	var latest *gitlab.ProjectEvent

	for event, err := range events {
		if err != nil {
			return nil, err
		}

		if event.TargetID == targetID {
			latest = event

			break
		}
	}

	return latest, nil
}
