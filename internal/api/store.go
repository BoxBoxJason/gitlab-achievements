package api

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// store answers the API's queries from the local database.
type store struct {
	conn *gorm.DB
}

// Summary returns ref's EXP total and identity.
func (s *store) Summary(ctx context.Context, ref string) (*Summary, error) {
	user, err := s.lookup(ctx, ref)
	if err != nil {
		return nil, err
	}

	summary := summaryOf(user)

	return &summary, nil
}

// Detail returns ref's whole record.
func (s *store) Detail(ctx context.Context, ref string) (*Detail, error) {
	user, err := s.lookup(ctx, ref)
	if err != nil {
		return nil, err
	}

	return s.detailOf(ctx, user)
}

// DetailByGitLabID returns the whole record of the user with that GitLab
// ID. Unlike Detail it never matches a username.
func (s *store) DetailByGitLabID(ctx context.Context, gitlabUserID int64) (*Detail, error) {
	if gitlabUserID <= 0 {
		return nil, fmt.Errorf("%w: %d", ErrUserUnknown, gitlabUserID)
	}

	user, err := firstUser(s.conn.WithContext(ctx), &db.User{GitLabUserID: gitlabUserID})
	if err != nil {
		return nil, err
	}

	if user == nil {
		return nil, fmt.Errorf("%w: %d", ErrUserUnknown, gitlabUserID)
	}

	return s.detailOf(ctx, user)
}

// Leaderboard returns one page of the instance ranked by EXP, all time or
// earned within span. Ties are broken by GitLab user ID.
func (s *store) Leaderboard(ctx context.Context, slice page, span window) (*Leaderboard, error) {
	var (
		entries []Entry
		total   int64
		err     error
		since   *time.Time
	)

	if span.period == PeriodAll {
		entries, total, err = s.allTimeLeaderboard(ctx, slice)
	} else {
		entries, total, err = s.periodLeaderboard(ctx, slice, span.since)
		since = &span.since
	}

	if err != nil {
		return nil, err
	}

	return &Leaderboard{
		Entries: entries,
		Limit:   slice.limit,
		Offset:  slice.offset,
		Total:   total,
		Period:  span.period,
		Since:   since,
	}, nil
}

// detailOf assembles a found user's whole record.
func (s *store) detailOf(ctx context.Context, user *db.User) (*Detail, error) {
	txn := s.conn.WithContext(ctx)

	counters, err := loadCounters(txn, user.ID)
	if err != nil {
		return nil, err
	}

	awards, err := loadAwards(txn, user.ID)
	if err != nil {
		return nil, err
	}

	rank, err := rankOf(txn, user)
	if err != nil {
		return nil, err
	}

	return &Detail{
		Summary:  summaryOf(user),
		Rank:     rank,
		Counters: counters,
		Awards:   awards,
	}, nil
}
