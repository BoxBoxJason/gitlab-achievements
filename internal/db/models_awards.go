package db

import (
	"time"
)

// ActivityProject records that a user was active in one project.
type ActivityProject struct {
	CreatedAt time.Time
	UpdatedAt time.Time
	User      User  `gorm:"constraint:OnDelete:CASCADE"`
	ID        int64 `gorm:"primarykey"`
	UserID    int64 `gorm:"not null;index:idx_user_project,unique"`
	ProjectID int64 `gorm:"not null;index:idx_user_project,unique"`
}

// AwardStatus is the delivery state of an Award on GitLab. Whether the
// recipient shows it on their profile is tracked by Award.ShownOnProfile.
type AwardStatus string

const (
	// AwardStatusPending means the award has been recorded locally but not
	// yet pushed to GitLab.
	AwardStatusPending AwardStatus = "pending"
	// AwardStatusAccepted means GitLab created the award.
	AwardStatusAccepted AwardStatus = "accepted"
	// AwardStatusFailed means GitLab rejected or failed to grant the award.
	AwardStatusFailed AwardStatus = "failed"
	// AwardStatusSuperseded means a higher tier of the same criteria is
	// delivered to GitLab instead of this one. The award still counts for EXP.
	AwardStatusSuperseded AwardStatus = "superseded"
)

// Award records that a user earned an achievement definition.
//
// GitLabUserAchievementID is the ID of the award on GitLab, zero until
// delivered. ShownOnProfile is read back from GitLab and records whether the
// recipient accepted the award onto their profile.
type Award struct {
	// AwardedAt is indexed for the period leaderboards, which filter on it.
	AwardedAt               time.Time `gorm:"index"`
	CreatedAt               time.Time
	UpdatedAt               time.Time
	Status                  AwardStatus           `gorm:"not null;default:pending"`
	User                    User                  `gorm:"constraint:OnDelete:CASCADE"`
	AchievementDefinition   AchievementDefinition `gorm:"constraint:OnDelete:CASCADE"`
	ID                      int64                 `gorm:"primarykey"`
	UserID                  int64                 `gorm:"not null;index:idx_user_achievement,unique"`
	AchievementDefinitionID int64                 `gorm:"not null;index:idx_user_achievement,unique"`
	GitLabUserAchievementID int64                 `gorm:"index;not null;default:0"`
	ShownOnProfile          bool                  `gorm:"not null;default:false"`
}

// HookScope names the kind of GitLab object a RegisteredHook is attached to.
type HookScope string

// RegisteredHook records a webhook this app registered on GitLab. TargetID
// is the group or project the hook is attached to, unique per scope.
type RegisteredHook struct {
	CreatedAt time.Time
	UpdatedAt time.Time
	Scope     HookScope `gorm:"not null;index:idx_scope_target,unique"`
	ID        int64     `gorm:"primarykey"`
	TargetID  int64     `gorm:"not null;index:idx_scope_target,unique"`
	HookID    int64     `gorm:"not null"`
}
