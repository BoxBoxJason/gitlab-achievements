package api

import (
	"time"
)

// Entry is one leaderboard row. ExpEarned is the EXP earned in the period
// ranked over, present only for a period leaderboard; ExpTotal is always
// the all-time total.
type Entry struct { //nolint:govet // see above: field order is for readers, not padding
	Summary

	ExpEarned *int64 `json:"exp_earned,omitempty"`
	Rank      int    `json:"rank"`
}

// Leaderboard is one page of the instance ranked by EXP. Total is the
// number of ranked users. Since is the start of the period, absent for all
// time.
type Leaderboard struct {
	Since   *time.Time `json:"since,omitempty"`
	Period  string     `json:"period"`
	Entries []Entry    `json:"entries"`
	Limit   int        `json:"limit"`
	Offset  int        `json:"offset"`
	Total   int64      `json:"total"`
}
