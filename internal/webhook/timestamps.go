package webhook

import (
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// actor is the username and avatar of the user an activity is credited to.
type actor struct {
	username  string
	avatarURL string
}

// userActor returns the payload user's username and avatar when they are
// actorID, and an empty actor otherwise.
func userActor(user *gitlab.User, actorID int64) actor {
	if user == nil || user.ID != actorID {
		return actor{}
	}

	return actor{username: user.Username, avatarURL: user.AvatarURL}
}

// eventUserActor is userActor for payloads typing their user as
// *gitlab.EventUser.
func eventUserActor(user *gitlab.EventUser, actorID int64) actor {
	if user == nil || user.ID != actorID {
		return actor{}
	}

	return actor{username: user.Username, avatarURL: user.AvatarURL}
}

// activityFrom specializes base to one kind, suffixing its dedup key with
// the kind. It matches the eventsapi package's helper.
func activityFrom(base *activity.Event, kind activity.Kind, count int64) activity.Event {
	event := *base
	event.Kind = kind
	event.Count = count
	event.DedupKey = base.DedupKey + ":" + string(kind)

	return event
}

// webhookTimeLayouts are the timestamp formats GitLab uses in webhook
// payloads.
//
//nolint:gochecknoglobals // a package-level lookup table, read-only after init
var webhookTimeLayouts = []string{
	time.RFC3339,
	"2006-01-02 15:04:05 MST",
	"2006-01-02 15:04:05 -0700",
}

// parseEventTime parses a payload timestamp, keeping its offset, or returns
// fallback when it is absent or unparsable.
func parseEventTime(raw string, fallback time.Time) time.Time {
	parsed, ok := parseTimestamp(raw)
	if !ok {
		return fallback
	}

	return parsed
}

// maxActionSkew is how far an action's timestamp may be from the delivery
// time before the delivery time is used instead.
const maxActionSkew = time.Hour

// parseActionTime parses the timestamp of the action a delivery reports,
// falling back to receivedAt when it is unparsable or further than
// maxActionSkew from it, since such timestamps can be set through the API.
//
// Proof: HOOK-TIME-1 in _proofs/checks/webhook/timestamps/README.md.
func parseActionTime(raw string, receivedAt time.Time) time.Time {
	parsed, ok := parseTimestamp(raw)
	if !ok {
		return receivedAt
	}

	skew := parsed.Sub(receivedAt)
	if skew > maxActionSkew || skew < -maxActionSkew {
		return receivedAt.In(parsed.Location())
	}

	return parsed
}

// parseTimestamp parses a payload timestamp, reporting whether any known
// layout matched.
func parseTimestamp(raw string) (time.Time, bool) {
	if raw == "" {
		return time.Time{}, false
	}

	for _, layout := range webhookTimeLayouts {
		parsed, err := time.Parse(layout, raw)
		if err == nil {
			return parsed, true
		}
	}

	return time.Time{}, false
}
