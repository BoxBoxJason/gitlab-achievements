package exclusion

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// userBatchSize is how many users Apply and SweepBots load at a time.
const userBatchSize = 200

// ErrOptOutDisabled reports that the operator turned self-service opt-out
// off.
var ErrOptOutDisabled = errors.New("opting out is disabled on this instance")

// BotLookup asks GitLab whether an account is a bot.
type BotLookup interface {
	IsBot(ctx context.Context, gitlabUserID int64) (bool, error)
}

// Filter applies a Policy to the users this app tracks, persisting each
// decision on the user's row so the read path can filter in SQL.
type Filter struct {
	conn        *gorm.DB
	lookup      BotLookup
	policy      Policy
	allowOptOut bool
}

// NewFilter builds a Filter. lookup may be nil, in which case bots are
// recognized by username alone.
func NewFilter(conn *gorm.DB, policy Policy, lookup BotLookup, allowOptOut bool) *Filter {
	return &Filter{conn: conn, policy: policy, lookup: lookup, allowOptOut: allowOptOut}
}

// AllowsOptOut reports whether users may opt themselves out.
func (f *Filter) AllowsOptOut() bool {
	return f.allowOptOut
}

// Check decides whether the GitLab user behind an activity takes part, and
// records the decision. It may ask GitLab whether the account is a bot, so
// it must be called outside any transaction. A failed GitLab lookup is
// logged, and the user is decided on what is already known.
func (f *Filter) Check(ctx context.Context, gitlabUserID int64, username string) (Reason, error) {
	if gitlabUserID <= 0 {
		// No such GitLab user exists: decide on the username alone.
		return f.policy.Decide(Subject{Username: username}), nil
	}

	user, err := f.load(ctx, gitlabUserID)
	if err != nil {
		return Included, err
	}

	subject := Subject{ID: gitlabUserID, Username: username}

	var checkedAt *time.Time

	if user != nil {
		subject.IsBot = user.IsBot
		subject.OptedOut = user.OptedOutAt != nil

		if subject.Username == "" {
			subject.Username = user.Username
		}
	}

	if f.needsLookup(user, subject) {
		isBot, lookupErr := f.lookup.IsBot(ctx, gitlabUserID)
		if lookupErr != nil {
			zap.L().Debug("could not ask gitlab whether a user is a bot, deciding by username for now",
				zap.Int64("gitlab_user_id", gitlabUserID),
				zap.Error(lookupErr),
			)
		} else {
			now := time.Now().UTC()
			checkedAt = &now
			subject.IsBot = isBot
		}
	}

	reason := f.policy.Decide(subject)

	return reason, f.record(ctx, user, subject, reason, checkedAt)
}

// Apply re-decides every tracked user against the current policy, using
// what is already known about bots, and returns how many decisions changed.
func (f *Filter) Apply(ctx context.Context) (int, error) {
	changed := 0

	err := eachUser(ctx, f.conn.WithContext(ctx), func(user *db.User) error {
		reason := f.policy.Decide(subjectOf(user))
		if Reason(user.ExcludedReason) == reason {
			return nil
		}

		changed++

		return f.setReason(ctx, user.ID, reason)
	})

	return changed, err
}

// SweepBots asks GitLab about every tracked user not yet classified as bot
// or not, and returns how many were excluded as bots. It is a no-op when
// bots are not excluded or there is no lookup.
func (f *Filter) SweepBots(ctx context.Context) (int, error) {
	if !f.policy.ExcludeBots || f.lookup == nil {
		return 0, nil
	}

	excluded := 0

	unchecked := f.conn.WithContext(ctx).Where("bot_checked_at IS NULL")

	err := eachUser(ctx, unchecked, func(user *db.User) error {
		reason, err := f.Check(ctx, user.GitLabUserID, user.Username)
		if err != nil {
			return err
		}

		if reason == Bot {
			excluded++
		}

		return nil
	})

	return excluded, err
}

// needsLookup reports whether GitLab should be asked whether user is a bot:
// bots are excluded, the user was never checked, and no reason that
// outranks being a bot applies.
func (f *Filter) needsLookup(user *db.User, subject Subject) bool {
	if !f.policy.ExcludeBots || f.lookup == nil {
		return false
	}

	if user != nil && user.BotCheckedAt != nil {
		return false
	}

	reason := f.policy.Decide(subject)

	return reason != OptedOut && reason != Configured
}
