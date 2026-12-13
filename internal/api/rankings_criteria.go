package api

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// ErrCriteriaUnknown reports a per-criteria ranking asked for a criteria
// this app defines no achievements for.
var ErrCriteriaUnknown = errors.New("no such criteria")

// CriteriaEntry is one row of a per-criteria ranking.
type CriteriaEntry struct {
	Username     string `json:"username"`
	AvatarURL    string `json:"avatar_url"`
	GitLabUserID int64  `json:"gitlab_user_id"`
	Count        int64  `json:"count"`
	// Tier is the highest tier the count reaches, 0 for none yet.
	Tier int64 `json:"tier"`
	Rank int   `json:"rank"`
}

// CriteriaLeaderboard ranks users by one criteria's counter.
type CriteriaLeaderboard struct {
	CriteriaKey string          `json:"criteria_key"`
	Entries     []CriteriaEntry `json:"entries"`
	Limit       int             `json:"limit"`
	Offset      int             `json:"offset"`
	Total       int64           `json:"total"`
}

// criteriaLeaderboard ranks users by one criteria's counter, reporting the
// highest tier each count reaches.
func (s *store) criteriaLeaderboard(ctx context.Context, criteriaKey string, slice page) (*CriteriaLeaderboard, error) {
	txn := s.conn.WithContext(ctx)

	definitions, err := definitionsOf(txn, criteriaKey)
	if err != nil {
		return nil, err
	}

	base := func() *gorm.DB {
		return db.Participating(txn.Table("progress_counters").
			Joins("JOIN users ON users.id = progress_counters.user_id")).
			Where("progress_counters.criteria_key = ? AND progress_counters.count > 0", criteriaKey)
	}

	var total int64

	err = base().Count(&total).Error
	if err != nil {
		return nil, fmt.Errorf("failed to count %q ranking: %w", criteriaKey, err)
	}

	var rows []struct {
		Username     string
		AvatarURL    string
		GitLabUserID int64
		Count        int64
	}

	err = base().
		Select("users.username AS username, users.avatar_url AS avatar_url, " +
			"users.git_lab_user_id AS git_lab_user_id, progress_counters.count AS count").
		Order("progress_counters.count DESC, users.git_lab_user_id ASC").
		Limit(slice.limit).
		Offset(slice.offset).
		Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to load %q ranking: %w", criteriaKey, err)
	}

	entries := make([]CriteriaEntry, 0, len(rows))

	for index, row := range rows {
		entries = append(entries, CriteriaEntry{
			Username:     row.Username,
			AvatarURL:    row.AvatarURL,
			GitLabUserID: row.GitLabUserID,
			Count:        row.Count,
			Tier:         tierReached(definitions, row.Count),
			Rank:         slice.offset + index + 1,
		})
	}

	return &CriteriaLeaderboard{
		CriteriaKey: criteriaKey,
		Entries:     entries,
		Limit:       slice.limit,
		Offset:      slice.offset,
		Total:       total,
	}, nil
}

// definitionsOf loads a criteria's tiers by ascending threshold, reporting
// ErrCriteriaUnknown when it has none.
func definitionsOf(txn *gorm.DB, criteriaKey string) ([]db.AchievementDefinition, error) {
	var definitions []db.AchievementDefinition

	err := txn.Where(&db.AchievementDefinition{CriteriaKey: criteriaKey}).Order("threshold ASC").Find(&definitions).Error
	if err != nil {
		return nil, fmt.Errorf("failed to load definitions for %q: %w", criteriaKey, err)
	}

	if len(definitions) == 0 {
		return nil, fmt.Errorf("%w: %q", ErrCriteriaUnknown, criteriaKey)
	}

	return definitions, nil
}

// tierReached returns the highest tier count reaches among definitions,
// which are sorted by threshold.
//
// Proof: RANK-3 in _proofs/Proofs/Api/Ranking.lean.
func tierReached(definitions []db.AchievementDefinition, count int64) int64 {
	var tier int64

	for i := range definitions {
		if count < definitions[i].Threshold {
			break
		}

		tier = max(tier, definitions[i].Tier)
	}

	return tier
}
