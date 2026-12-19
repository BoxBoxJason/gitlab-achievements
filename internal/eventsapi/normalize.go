// Package eventsapi translates what GitLab's REST APIs report about past
// activity into normalized activity, for the backfill and the reconciliation
// sync.
//
// Dedup keys match, byte for byte, the ones internal/webhook derives for the
// same activity:
//
//	push .......... push:<project>:<ref>:<after>       (push_data.commit_to)
//	tag push ...... tag_push:<project>:<ref>:<after>
//	merge request . merge_request:<id>:<action>        (target_id)
//	issue ......... issue:<id>:<action>                (target_id)
//	milestone ..... milestone:<id>:closed              (target_id)
//	comment ....... note:<id>                          (note.id)
//	review comment  note:<id>:review_comment           (a DiffNote's note.id)
//	pipeline ...... pipeline:<id>
//	build fixed ... pipeline:<id>:pipeline_fixed
//	landed merge .. merge_request:<id>:landed          (merge requests API)
//	release ....... release:<project>:<tag>            (releases API)
//	wiki page ..... wiki_page:<project path>:<slug>    (wiki_page.slug)
//
// Jobs, deployments, emoji reactions, resolved discussions, fast merges,
// closed incidents and resolved vulnerabilities are not reported by these APIs
// and are only produced by the webhook path.
package eventsapi

import (
	"fmt"
	"strings"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// GitLab's action_name values in Events API responses. They differ from
// client-go's EventTypeValue constants, which are the request filter values.
const (
	actionOpened    = "opened"
	actionClosed    = "closed"
	actionAccepted  = "accepted"
	actionMerged    = "merged"
	actionApproved  = "approved"
	actionCommented = "commented on"
)

// Dedup-key action names, shared with the webhook path.
const (
	keyActionOpened   = "opened"
	keyActionClosed   = "closed"
	keyActionMerged   = "merged"
	keyActionApproved = "approved"
)

// push_data field values.
const (
	pushActionCreated = "created"
	refTypeBranch     = "branch"
	refTypeTag        = "tag"
)

// Ref prefixes, restored on push_data's short ref names.
const (
	branchRefPrefix = "refs/heads/"
	tagRefPrefix    = "refs/tags/"
)

// nullSHA is the SHA webhook payloads report for a missing ref. push_data
// leaves the field empty instead.
const nullSHA = "0000000000000000000000000000000000000000"

// NormalizeProjectEvent translates one GitLab project event into the
// normalized activities it represents, if any. Events without an author are
// dropped.
func NormalizeProjectEvent(event *gitlab.ProjectEvent) []activity.Event {
	if event == nil || event.AuthorID == 0 {
		return nil
	}

	base := eventBase(event)

	// A push is recognized by its push_data ref type.
	if event.PushData.RefType != "" {
		return pushActivities(event, &base)
	}

	return targetActivities(event, &base)
}

// eventBase returns the fields every activity derived from event shares.
func eventBase(event *gitlab.ProjectEvent) activity.Event {
	return activity.Event{
		OccurredAt:     ParseEventTime(event.CreatedAt),
		ActorUsername:  EventAuthorUsername(event),
		ActorAvatarURL: event.Author.AvatarURL,
		ActorID:        event.AuthorID,
		ProjectID:      event.ProjectID,
	}
}

// pushActivities derives the activities a push represents: the push
// itself and the branch or tag it created, if any. Commits are counted by
// AuthoredCommits.
func pushActivities(event *gitlab.ProjectEvent, base *activity.Event) []activity.Event {
	base.DedupKey = pushDedupKey(event)

	activities := []activity.Event{activityFrom(base, activity.KindPush, 1)}
	created := event.PushData.Action == pushActionCreated

	// A tag push counts no commits.
	if event.PushData.RefType == refTypeTag {
		if created {
			activities = append(activities, activityFrom(base, activity.KindTagCreated, 1))
		}

		return activities
	}

	if created && event.PushData.RefType == refTypeBranch {
		activities = append(activities, activityFrom(base, activity.KindBranchCreated, 1))
	}

	return activities
}

// pushDedupKey builds the key the webhook path derives for the same push,
// qualifying the short ref name push_data carries.
//
// Proof: KEY-3, KEY-4 in _proofs/Proofs/Events/DedupKeys.lean.
func pushDedupKey(event *gitlab.ProjectEvent) string {
	prefix, keyKind := branchRefPrefix, "push"
	if event.PushData.RefType == refTypeTag {
		prefix, keyKind = tagRefPrefix, "tag_push"
	}

	ref := prefix + event.PushData.Ref

	// An empty commit_to is a ref deletion.
	after := event.PushData.CommitTo
	if after == "" {
		after = nullSHA
	}

	return fmt.Sprintf("%s:%d:%s:%s", keyKind, event.ProjectID, ref, after)
}

// targetActivities derives the activity a non-push event represents: one
// action on one merge request, issue, milestone or note, keyed on the target.
func targetActivities(event *gitlab.ProjectEvent, base *activity.Event) []activity.Event {
	kind, key, ok := targetKind(event)
	if !ok {
		return nil
	}

	base.Kind = kind
	base.DedupKey = key
	base.Count = 1

	if kind == activity.KindComment && reviewNote(event) {
		return []activity.Event{*base, activityFrom(base, activity.KindReviewComment, 1)}
	}

	return []activity.Event{*base}
}

// reviewNote reports whether a note event is a comment on a line of a merge
// request's diff.
func reviewNote(event *gitlab.ProjectEvent) bool {
	folded := strings.ToLower(strings.ReplaceAll(event.TargetType, "_", ""))

	return folded == "diffnote" && normalizeTargetType(event.Note.NoteableType) == targetMergeRequest
}

// activityFrom specializes base to one kind, suffixing its dedup key with
// the kind. It matches the webhook package's helper.
func activityFrom(base *activity.Event, kind activity.Kind, count int64) activity.Event {
	event := *base
	event.Kind = kind
	event.Count = count
	event.DedupKey = base.DedupKey + ":" + string(kind)

	return event
}

// EventAuthorUsername returns the author's username from whichever field
// the event fills.
func EventAuthorUsername(event *gitlab.ProjectEvent) string {
	if event.AuthorUsername != "" {
		return event.AuthorUsername
	}

	return event.Author.Username
}
