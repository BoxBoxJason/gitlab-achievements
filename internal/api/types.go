package api

import (
	"errors"
	"time"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// ErrUserUnknown reports that no activity was recorded for the requested
// user.
var ErrUserUnknown = errors.New("no activity recorded for this user")

// Summary is a user's identity and EXP total. AvatarURL is the avatar
// GitLab last reported, empty if none.
// so a page loads the image from the instance.
type Summary struct {
	Username     string `json:"username"`
	AvatarURL    string `json:"avatar_url"`
	GitLabUserID int64  `json:"gitlab_user_id"`
	ExpTotal     int64  `json:"exp_total"`
}

// Counter is one criteria's running total for a user.
type Counter struct {
	CriteriaKey string `json:"criteria_key"`
	Count       int64  `json:"count"`
}

// EarnedTier is one achievement tier a user holds. Status is the award's
// delivery state on GitLab; ShownOnProfile is whether the recipient
// accepted it onto their profile.
type EarnedTier struct {
	AwardedAt      time.Time      `json:"awarded_at"`
	CriteriaKey    string         `json:"criteria_key"`
	Name           string         `json:"name"`
	Description    string         `json:"description"`
	Status         db.AwardStatus `json:"status"`
	Tier           int64          `json:"tier"`
	Threshold      int64          `json:"threshold"`
	ExpReward      int64          `json:"exp_reward"`
	ShownOnProfile bool           `json:"shown_on_profile"`
}

// Detail is a user's whole record: their EXP, criteria counters and earned
// tiers. Counters and Awards encode as [] when empty. Field order favours
// readability of the JSON over alignment.
type Detail struct { //nolint:govet // see above: field order is for readers, not padding
	Summary

	// Rank is the user's position on the all-time leaderboard.
	Rank     int          `json:"rank"`
	Counters []Counter    `json:"counters"`
	Awards   []EarnedTier `json:"awards"`
}
