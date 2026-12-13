package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

const (
	// maxLeaderboardOffset caps the offset parameter.
	maxLeaderboardOffset = 1_000_000

	// PeriodAll ranks by EXP held, regardless of when it was earned.
	PeriodAll = "all"

	// The rolling periods a leaderboard can be ranked over.
	day   = 24 * time.Hour
	week  = 7 * day
	month = 30 * day
	year  = 365 * day
)

// periods are the rolling windows a leaderboard can be ranked over.
//
//nolint:gochecknoglobals // a package-level lookup table, read-only after init
var periods = map[string]time.Duration{
	"day":   day,
	"week":  week,
	"month": month,
	"year":  year,
}

// page is one slice of a ranking.
type page struct {
	limit  int
	offset int
}

// window is the span a leaderboard ranks EXP earned over. A period of
// PeriodAll means all time, and since is then unused.
type window struct {
	since  time.Time
	period string
}

// parsePage parses the limit and offset query parameters, rejecting
// out-of-range values.
func parsePage(req *http.Request) (page, error) {
	limit, err := leaderboardLimit(req.URL.Query().Get("limit"))
	if err != nil {
		return page{}, err
	}

	raw := req.URL.Query().Get("offset")
	if raw == "" {
		return page{limit: limit}, nil
	}

	offset, err := strconv.Atoi(raw)
	if err != nil || offset < 0 || offset > maxLeaderboardOffset {
		return page{}, fmt.Errorf("offset must be a number between 0 and %d", maxLeaderboardOffset)
	}

	return page{limit: limit, offset: offset}, nil
}

// parseWindow resolves the period and since query parameters, which are
// two ways of saying the same thing and so may not both be given.
func parseWindow(req *http.Request, now time.Time) (window, error) {
	period := req.URL.Query().Get("period")
	rawSince := req.URL.Query().Get("since")

	if period != "" && rawSince != "" {
		return window{}, errors.New("give either period or since, not both")
	}

	if rawSince != "" {
		since, err := time.Parse(time.RFC3339, rawSince)
		if err != nil {
			return window{}, errors.New("since must be an RFC 3339 timestamp, e.g. 2026-01-01T00:00:00Z")
		}

		return window{since: since.UTC(), period: "custom"}, nil
	}

	if period == "" || period == PeriodAll {
		return window{period: PeriodAll}, nil
	}

	span, ok := periods[period]
	if !ok {
		return window{}, errors.New("period must be one of all, day, week, month, year")
	}

	return window{since: now.Add(-span).UTC(), period: period}, nil
}

// allTimeLeaderboard ranks users by the EXP they hold.
func (s *store) allTimeLeaderboard(ctx context.Context, slice page) ([]Entry, int64, error) {
	txn := s.conn.WithContext(ctx)

	var total int64

	err := db.Participating(txn.Model(&db.User{})).Count(&total).Error
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count leaderboard: %w", err)
	}

	var users []db.User

	// git_lab_user_id is gorm's column name for GitLabUserID.
	err = db.Participating(txn).
		Order("exp_total DESC, git_lab_user_id ASC").
		Limit(slice.limit).
		Offset(slice.offset).
		Find(&users).Error
	if err != nil {
		return nil, 0, fmt.Errorf("failed to load leaderboard: %w", err)
	}

	entries := make([]Entry, 0, len(users))

	for index := range users {
		entries = append(entries, Entry{
			Summary: summaryOf(&users[index]),
			Rank:    slice.offset + index + 1,
		})
	}

	return entries, total, nil
}

// periodRow is one user's EXP earned inside a window.
type periodRow struct {
	Username     string
	AvatarURL    string
	GitLabUserID int64
	ExpTotal     int64
	Earned       int64
}

// periodLeaderboard ranks users by the EXP of the tiers they were awarded
// within the window, using a JOIN of awards and definitions.
func (s *store) periodLeaderboard(ctx context.Context, slice page, since time.Time) ([]Entry, int64, error) {
	base := func() *gorm.DB {
		return db.Participating(s.conn.WithContext(ctx).Table("awards").
			Joins("JOIN achievement_definitions ON achievement_definitions.id = awards.achievement_definition_id").
			Joins("JOIN users ON users.id = awards.user_id")).
			Where("awards.awarded_at >= ?", since)
	}

	var total int64

	err := base().Distinct("awards.user_id").Count(&total).Error
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count period leaderboard: %w", err)
	}

	var rows []periodRow

	err = base().
		Select("users.username AS username, users.avatar_url AS avatar_url, users.git_lab_user_id AS git_lab_user_id, " +
			"users.exp_total AS exp_total, SUM(achievement_definitions.exp_reward) AS earned").
		Group("users.id, users.username, users.avatar_url, users.git_lab_user_id, users.exp_total").
		Order("earned DESC, users.git_lab_user_id ASC").
		Limit(slice.limit).
		Offset(slice.offset).
		Scan(&rows).Error
	if err != nil {
		return nil, 0, fmt.Errorf("failed to load period leaderboard: %w", err)
	}

	entries := make([]Entry, 0, len(rows))

	for index, row := range rows {
		earned := row.Earned
		entries = append(entries, Entry{
			Summary: Summary{
				Username:     row.Username,
				AvatarURL:    row.AvatarURL,
				GitLabUserID: row.GitLabUserID,
				ExpTotal:     row.ExpTotal,
			},
			ExpEarned: &earned,
			Rank:      slice.offset + index + 1,
		})
	}

	return entries, total, nil
}

// rankOf returns user's position on the all-time leaderboard, ordered as
// allTimeLeaderboard orders it.
//
// Proof: RANK-1, RANK-2 in _proofs/Proofs/Api/Ranking.lean.
func rankOf(txn *gorm.DB, user *db.User) (int, error) {
	var ahead int64

	err := db.Participating(txn.Model(&db.User{})).
		Where("exp_total > ? OR (exp_total = ? AND git_lab_user_id < ?)", user.ExpTotal, user.ExpTotal, user.GitLabUserID).
		Count(&ahead).Error
	if err != nil {
		return 0, fmt.Errorf("failed to rank user %d: %w", user.GitLabUserID, err)
	}

	return int(ahead) + 1, nil
}

// summaryOf is a user's identity and EXP total.
func summaryOf(user *db.User) Summary {
	return Summary{
		Username:     user.Username,
		AvatarURL:    user.AvatarURL,
		GitLabUserID: user.GitLabUserID,
		ExpTotal:     user.ExpTotal,
	}
}
