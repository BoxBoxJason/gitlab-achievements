package eventsapi

import (
	"fmt"
	"strings"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// targetKind maps a non-push event onto its activity kind and dedup key,
// reporting false for untracked events.
func targetKind(event *gitlab.ProjectEvent) (activity.Kind, string, bool) {
	action := strings.ToLower(event.ActionName)

	switch normalizeTargetType(event.TargetType) {
	case targetMergeRequest:
		return mergeRequestKind(event, action)
	case targetIssue:
		kind, keyAction, ok := issueKind(action)
		if !ok {
			return "", "", false
		}

		return kind, fmt.Sprintf("issue:%d:%s", event.TargetID, keyAction), true
	case targetMilestone:
		if action != actionClosed {
			return "", "", false
		}

		return activity.KindMilestoneClosed, fmt.Sprintf("milestone:%d:%s", event.TargetID, keyActionClosed), true
	case targetNote:
		// System notes are not user comments.
		if action != actionCommented || event.Note.System {
			return "", "", false
		}

		return activity.KindComment, fmt.Sprintf("note:%d", noteID(event)), true
	case targetUnknown:
		return "", "", false
	}

	return "", "", false
}

// noteID returns the note's ID, falling back to the event's target ID.
func noteID(event *gitlab.ProjectEvent) int64 {
	if event.Note.ID != 0 {
		return event.Note.ID
	}

	return event.TargetID
}

// mergeRequestKind maps a merge request event's action onto its activity
// kind and dedup key. Approval keys are scoped to the approver.
func mergeRequestKind(event *gitlab.ProjectEvent, action string) (activity.Kind, string, bool) {
	key := func(keyAction string) string {
		return fmt.Sprintf("merge_request:%d:%s", event.TargetID, keyAction)
	}

	switch action {
	case actionOpened:
		return activity.KindMergeRequestOpened, key(keyActionOpened), true
	case actionAccepted, actionMerged:
		return activity.KindMergeRequestMerged, key(keyActionMerged), true
	case actionApproved:
		return activity.KindMergeRequestApproved,
			fmt.Sprintf("%s:%d", key(keyActionApproved), event.AuthorID), true
	case actionClosed:
		return activity.KindMergeRequestClosed, key(keyActionClosed), true
	}

	return "", "", false
}

// issueKind maps an issue event's action onto its activity kind and the
// action name its dedup key carries.
func issueKind(action string) (activity.Kind, string, bool) {
	switch action {
	case actionOpened:
		return activity.KindIssueOpened, keyActionOpened, true
	case actionClosed:
		return activity.KindIssueClosed, keyActionClosed, true
	}

	return "", "", false
}

// targetType is the canonical spelling of an event's target type.
type targetType string

const (
	targetMergeRequest targetType = "mergerequest"
	targetIssue        targetType = "issue"
	targetMilestone    targetType = "milestone"
	targetNote         targetType = "note"
	targetUnknown      targetType = ""
)

// normalizeTargetType folds GitLab's target type spellings, case and
// separators ignored, onto a single value each. Work items are issues.
func normalizeTargetType(raw string) targetType {
	folded := strings.ToLower(strings.ReplaceAll(raw, "_", ""))

	switch folded {
	case "mergerequest":
		return targetMergeRequest
	case "issue", "workitem":
		return targetIssue
	case "milestone":
		return targetMilestone
	case "note", "discussionnote", "diffnote":
		return targetNote
	}

	return targetUnknown
}
