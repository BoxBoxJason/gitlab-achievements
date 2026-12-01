package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// mergeAwards pairs each award with its definition, dropping awards whose
// definition no longer exists.
func mergeAwards(rows []db.Award, byID map[int64]db.AchievementDefinition) []EarnedTier {
	tiers := make([]EarnedTier, 0, len(rows))

	for i := range rows {
		row := &rows[i]

		definition, ok := byID[row.AchievementDefinitionID]
		if !ok {
			continue
		}

		tiers = append(tiers, EarnedTier{
			AwardedAt:      row.AwardedAt,
			CriteriaKey:    definition.CriteriaKey,
			Name:           definition.Name,
			Description:    definition.Description,
			Status:         row.Status,
			Tier:           definition.Tier,
			Threshold:      definition.Threshold,
			ExpReward:      definition.ExpReward,
			ShownOnProfile: row.ShownOnProfile,
		})
	}

	sortTiers(tiers)

	return tiers
}

// sortTiers orders tiers by criteria, then tier.
func sortTiers(tiers []EarnedTier) {
	slices.SortFunc(tiers, func(a, b EarnedTier) int {
		return cmp.Or(
			cmp.Compare(a.CriteriaKey, b.CriteriaKey),
			cmp.Compare(a.Tier, b.Tier),
		)
	})
}

// lookup resolves the {ref} path segment to a user: as a GitLab user ID
// first when it is numeric, then as a username, preferring the most
// recently updated row.
func (s *store) lookup(ctx context.Context, ref string) (*db.User, error) {
	txn := s.conn.WithContext(ctx)

	// Guarded on > 0: gorm skips zero-valued struct fields, so a zero ID
	// would match any user.
	userID, parseErr := strconv.ParseInt(ref, 10, 64)
	if parseErr == nil && userID > 0 {
		user, lookupErr := firstUser(txn, &db.User{GitLabUserID: userID})
		if lookupErr != nil {
			return nil, lookupErr
		}

		if user != nil {
			return user, nil
		}
	}

	user, err := firstUser(txn.Order("updated_at DESC"), &db.User{Username: ref})
	if err != nil {
		return nil, err
	}

	if user == nil {
		return nil, fmt.Errorf("%w: %q", ErrUserUnknown, ref)
	}

	return user, nil
}

// firstUser runs one user query, returning nil for no match. Excluded
// users are not matched.
func firstUser(txn *gorm.DB, where *db.User) (*db.User, error) {
	var user db.User

	err := txn.Where(where).Scopes(db.Participating).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil //nolint:nilnil // a miss is not an error here, see the doc comment
	}

	if err != nil {
		return nil, fmt.Errorf("failed to look up user: %w", err)
	}

	return &user, nil
}

// loadCounters loads a user's criteria totals, ordered by criteria key.
func loadCounters(txn *gorm.DB, userID int64) ([]Counter, error) {
	var rows []db.ProgressCounter

	err := txn.Where(&db.ProgressCounter{UserID: userID}).Order("criteria_key ASC").Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to load progress counters for user %d: %w", userID, err)
	}

	counters := make([]Counter, 0, len(rows))
	for i := range rows {
		counters = append(counters, Counter{CriteriaKey: rows[i].CriteriaKey, Count: rows[i].Count})
	}

	return counters, nil
}

// loadAwards loads the tiers a user holds with their definitions, whatever
// the awards' delivery status.
func loadAwards(txn *gorm.DB, userID int64) ([]EarnedTier, error) {
	var rows []db.Award

	err := txn.Where(&db.Award{UserID: userID}).Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to load awards for user %d: %w", userID, err)
	}

	if len(rows) == 0 {
		return []EarnedTier{}, nil
	}

	definitionIDs := make([]int64, 0, len(rows))
	for i := range rows {
		definitionIDs = append(definitionIDs, rows[i].AchievementDefinitionID)
	}

	var definitions []db.AchievementDefinition

	err = txn.Where("id IN (?)", definitionIDs).Find(&definitions).Error
	if err != nil {
		return nil, fmt.Errorf("failed to load achievement definitions for user %d: %w", userID, err)
	}

	byID := make(map[int64]db.AchievementDefinition, len(definitions))
	for i := range definitions {
		byID[definitions[i].ID] = definitions[i]
	}

	return mergeAwards(rows, byID), nil
}
