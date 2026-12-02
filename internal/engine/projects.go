package engine

import (
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/exclusion"
)

// evaluateProjects adds the event's project to the user's project set and,
// when the set changed, recomputes the projects-contributed criteria. It
// returns how many tiers were newly awarded. Events without a project are
// ignored.
func evaluateProjects(txn *gorm.DB, userID int64, event *activity.Event) (int, error) {
	projectID := event.ProjectID
	if projectID <= 0 {
		return 0, nil
	}

	known, err := knownProject(txn, userID, projectID)
	if err != nil || known {
		return 0, err
	}

	err = txn.Create(&db.ActivityProject{UserID: userID, ProjectID: projectID}).Error
	if err != nil {
		return 0, fmt.Errorf("failed to record project %d for user %d: %w", projectID, userID, err)
	}

	var count int64

	err = txn.Model(&db.ActivityProject{}).Where("user_id = ?", userID).Count(&count).Error
	if err != nil {
		return 0, fmt.Errorf("failed to count projects for user %d: %w", userID, err)
	}

	err = setCounter(txn, userID, catalog.CriteriaProjectsContributed, count)
	if err != nil {
		return 0, err
	}

	return awardReachedTiers(txn, userID, catalog.CriteriaProjectsContributed, count, event.OccurredAt)
}

// knownProject reports whether the user already has projectID in their set.
func knownProject(txn *gorm.DB, userID, projectID int64) (bool, error) {
	var seen int64

	err := txn.Model(&db.ActivityProject{}).
		Where("user_id = ? AND project_id = ?", userID, projectID).
		Count(&seen).Error
	if err != nil {
		return false, fmt.Errorf("failed to check project %d for user %d: %w", projectID, userID, err)
	}

	return seen > 0, nil
}

// evaluateRepeat adds an already-processed event's project to the user's
// project set. It returns how many tiers were newly awarded.
func evaluateRepeat(txn *gorm.DB, event *activity.Event) (int, error) {
	if event.ProjectID <= 0 {
		return 0, nil
	}

	user, found, err := knownParticipant(txn, event.ActorID)
	if err != nil || !found {
		return 0, err
	}

	known, err := knownProject(txn, user.ID, event.ProjectID)
	if err != nil || known {
		return 0, err
	}

	err = claimParticipant(txn, &user)
	if err != nil {
		return 0, err
	}

	awarded, err := evaluateProjects(txn, user.ID, event)
	if err != nil || awarded == 0 {
		return 0, err
	}

	_, err = persistExp(txn, user.ID)
	if err != nil {
		return 0, err
	}

	return awarded, nil
}

// knownParticipant returns the local row of an included user, reporting
// false for an unknown or excluded user.
func knownParticipant(txn *gorm.DB, gitlabUserID int64) (db.User, bool, error) {
	var user db.User

	err := txn.Where(&db.User{GitLabUserID: gitlabUserID}).First(&user).Error

	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return user, false, nil
	case err != nil:
		return user, false, fmt.Errorf("failed to resolve user %d: %w", gitlabUserID, err)
	}

	return user, user.ExcludedReason == string(exclusion.Included), nil
}
