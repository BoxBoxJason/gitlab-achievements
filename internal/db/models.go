package db

import (
	"time"
)

// User maps a GitLab user to their local achievement records.
//
// ExpTotal is the sum of ExpReward over the user's awards. ExcludedReason is
// empty for a participating user, and otherwise says why they are excluded
// (see the exclusion package). IsBot and BotCheckedAt cache GitLab's bot
// flag. OptedOutAt records the user's opt-out. AvatarURL is the last avatar
// GitLab reported for the user.
type User struct {
	CreatedAt      time.Time
	UpdatedAt      time.Time
	BotCheckedAt   *time.Time
	OptedOutAt     *time.Time
	Username       string `gorm:"not null"`
	AvatarURL      string `gorm:"not null;default:''"`
	ExcludedReason string `gorm:"not null;default:'';index"`
	ID             int64  `gorm:"primarykey"`
	GitLabUserID   int64  `gorm:"uniqueIndex;not null"`
	ExpTotal       int64  `gorm:"column:exp_total;not null;default:0"`
	IsBot          bool   `gorm:"not null;default:false"`
}

// AchievementDefinition mirrors one GitLab achievement: the criteria and
// tier it corresponds to, and the threshold that earns it.
//
// Name, Description and AvatarKey are the values last pushed to GitLab;
// AvatarKey is catalog.Entry.AvatarKey and is stored in the avatar_path
// column. Threshold and ExpReward are local only.
type AchievementDefinition struct {
	CreatedAt           time.Time
	UpdatedAt           time.Time
	CriteriaKey         string `gorm:"not null;index:idx_criteria_tier,unique"`
	Name                string `gorm:"not null"`
	Description         string
	AvatarKey           string `gorm:"column:avatar_path"`
	GitLabAchievementID int64  `gorm:"uniqueIndex;not null"`
	ID                  int64  `gorm:"primarykey"`
	Tier                int64  `gorm:"not null;index:idx_criteria_tier,unique"`
	Threshold           int64  `gorm:"not null"`
	ExpReward           int64  `gorm:"column:exp_reward;not null;default:0"`
}

// ProgressCounter tracks a single user's running total for a given
// achievement criteria, independent of any specific tier's threshold.
type ProgressCounter struct {
	CreatedAt   time.Time
	UpdatedAt   time.Time
	CriteriaKey string `gorm:"not null;index:idx_user_criteria,unique"`
	User        User   `gorm:"constraint:OnDelete:CASCADE"`
	ID          int64  `gorm:"primarykey"`
	UserID      int64  `gorm:"not null;index:idx_user_criteria,unique"`
	Count       int64  `gorm:"not null;default:0"`
}

// ActivityDay records that a user was active on one calendar day. Date is a
// YYYY-MM-DD string.
type ActivityDay struct {
	CreatedAt time.Time
	UpdatedAt time.Time
	Date      string `gorm:"not null;index:idx_user_date,unique"`
	User      User   `gorm:"constraint:OnDelete:CASCADE"`
	ID        int64  `gorm:"primarykey"`
	UserID    int64  `gorm:"not null;index:idx_user_date,unique"`
	// NightOwl and EarlyBird record activity in those parts of the day. Once
	// set, they stay set.
	NightOwl  bool `gorm:"not null;default:false"`
	EarlyBird bool `gorm:"not null;default:false"`
}

// ProcessedEvent records that a GitLab event has already been ingested, so
// that redelivered or replayed events can be discarded idempotently.
type ProcessedEvent struct {
	ProcessedAt time.Time `gorm:"not null"`
	CreatedAt   time.Time
	EventID     string `gorm:"uniqueIndex;not null"`
	EventType   string `gorm:"not null"`
	ID          int64  `gorm:"primarykey"`
}

const (
	// HookScopeGroup is a webhook registered on a top-level group, covering
	// every project in that group and its subgroups. Requires Premium.
	HookScopeGroup HookScope = "group"
	// HookScopeProject is a webhook registered on a single project, used on
	// instances where group webhooks are unavailable.
	HookScopeProject HookScope = "project"
)
