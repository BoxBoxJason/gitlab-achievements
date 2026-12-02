package db

import (
	"time"
)

// Session is a browser's authenticated session with the read API.
//
// ID is the SHA-256 of the session cookie's value. AccessToken and
// RefreshToken are GitLab tokens, encrypted and bound to the row.
// TokenExpiresAt is the access token's expiry, when known, and ExpiresAt the
// session's own.
type Session struct {
	CreatedAt      time.Time
	ExpiresAt      time.Time `gorm:"not null;index"`
	TokenExpiresAt *time.Time
	ID             string `gorm:"primarykey;size:64"`
	AccessToken    string `gorm:"not null"`
	RefreshToken   string `gorm:"not null;default:''"`
}

// SyncState stores backfill cursors and reconciliation watermarks, keyed by
// an arbitrary caller-defined key (for example a criteria key or job name).
type SyncState struct {
	UpdatedAt time.Time
	Key       string `gorm:"uniqueIndex;not null"`
	Value     string `gorm:"not null"`
	ID        int64  `gorm:"primarykey"`
}

// Lease is a cross-process mutex held in the database. Owner identifies the
// holder and ExpiresAt when its claim lapses without renewal. Times come from
// the application clocks.
type Lease struct {
	ExpiresAt time.Time `gorm:"not null"`
	Name      string    `gorm:"uniqueIndex;not null;size:64"`
	Owner     string    `gorm:"not null;size:64"`
	ID        int64     `gorm:"primarykey"`
}
