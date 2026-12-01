package bootstrap

import (
	"context"
	"errors"
	"fmt"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
	"golang.org/x/time/rate"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// hookSync carries the state one synchronization pass threads through the
// sweep.
type hookSync struct {
	read  hookTargetLister
	write hookManager
	conn  *gorm.DB
	// limiter paces the sweep per target; nil paces nothing.
	limiter    *rate.Limiter
	webhookURL string
	secret     string
	report     WebhookReport
}

// run sweeps every target the chosen scope covers.
func (s *hookSync) run(ctx context.Context, scope db.HookScope) error {
	if scope == db.HookScopeGroup {
		return s.syncGroups(ctx)
	}

	return s.syncProjects(ctx)
}

// syncGroups registers a hook on every non-archived top-level group.
func (s *hookSync) syncGroups(ctx context.Context) error {
	opt := &gitlab.ListGroupsOptions{
		ListOptions:  gitlab.ListOptions{Pagination: keysetPagination, PerPage: hookPageSize},
		TopLevelOnly: new(true),
		AllAvailable: new(true),
		Archived:     new(false),
	}

	for group, err := range s.read.ListGroups(opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list top-level groups: %w", err)
		}

		err = s.syncTarget(ctx, &groupHookTarget{write: s.write, groupID: group.ID})
		if err != nil {
			return err
		}
	}

	return nil
}

// syncProjects registers a hook on every non-archived, group-owned
// project.
func (s *hookSync) syncProjects(ctx context.Context) error {
	opt := &gitlab.ListProjectsOptions{
		ListOptions: gitlab.ListOptions{
			Pagination: keysetPagination,
			PerPage:    hookPageSize,
			OrderBy:    "id",
			Sort:       "asc",
		},
		Archived: new(false),
		Simple:   new(true),
	}

	for project, err := range s.read.ListProjects(opt, gitlab.WithContext(ctx)) {
		if err != nil {
			return fmt.Errorf("failed to list projects: %w", err)
		}

		if !gitlabclient.ProjectOwnedByGroup(project) {
			continue
		}

		err = s.syncTarget(ctx, &projectHookTarget{write: s.write, projectID: project.ID})
		if err != nil {
			return err
		}
	}

	return nil
}

// syncTarget brings one target's hook in line with the desired
// configuration and records its ID. A stored ID is edited directly; when
// there is none, or the hook was deleted, the target's hooks are scanned by
// URL and the matching one adopted, or a new one registered. Transient
// failures are returned.
func (s *hookSync) syncTarget(ctx context.Context, target hookTarget) error {
	err := s.pace(ctx)
	if err != nil {
		return err
	}

	storedID, err := loadHookID(s.conn, target.scope(), target.id())
	if err != nil {
		return err
	}

	if storedID != 0 {
		hookID, reuseErr := s.reuseStoredHook(ctx, target, storedID)
		if reuseErr != nil {
			return s.handleTargetError(target, reuseErr)
		}

		if hookID != 0 {
			s.report.Targets++
			s.report.Updated++

			return storeHookID(s.conn, target.scope(), target.id(), hookID)
		}
	}

	created, err := s.recoverHook(ctx, target)
	if err != nil {
		return s.handleTargetError(target, err)
	}

	s.report.Targets++

	if created {
		s.report.Created++
	} else {
		s.report.Updated++
	}

	return nil
}

// sweepLimiter builds the sweep's rate limiter, or nil when perSecond is
// not positive.
func sweepLimiter(perSecond float64) *rate.Limiter {
	if perSecond <= 0 {
		return nil
	}

	return rate.NewLimiter(rate.Limit(perSecond), hookSweepBurst)
}

// pace waits for the sweep's rate cap to admit the next target.
func (s *hookSync) pace(ctx context.Context) error {
	return paceSweep(ctx, s.limiter)
}

// paceSweep waits for limiter to admit the next target. A nil limiter
// returns immediately.
func paceSweep(ctx context.Context, limiter *rate.Limiter) error {
	if limiter == nil {
		return nil
	}

	err := limiter.Wait(ctx)
	if err != nil {
		return fmt.Errorf("hook sweep interrupted while pacing: %w", err)
	}

	return nil
}

// reuseStoredHook re-applies the desired configuration to the hook
// identified by storedID, returning its ID, or 0 when the hook was deleted.
// The edit is unconditional, as GitLab never returns a hook's token.
func (s *hookSync) reuseStoredHook(ctx context.Context, target hookTarget, storedID int64) (int64, error) {
	hookID, err := target.edit(ctx, storedID, s.webhookURL, s.secret)

	switch {
	case err == nil:
		return hookID, nil
	case errors.Is(err, gitlab.ErrNotFound):
		return 0, nil
	default:
		return 0, fmt.Errorf("failed to update stored hook %d: %w", storedID, err)
	}
}

// recoverHook scans the target's hooks by URL, adopting a matching one or
// registering a new one, and persists its ID. It reports whether a hook was
// created.
func (s *hookSync) recoverHook(ctx context.Context, target hookTarget) (bool, error) {
	existing, err := target.list(ctx)
	if err != nil {
		return false, fmt.Errorf("failed to list hooks: %w", err)
	}

	for _, hook := range existing {
		if hook.url != s.webhookURL {
			continue
		}

		hookID, editErr := target.edit(ctx, hook.id, s.webhookURL, s.secret)
		if editErr != nil {
			return false, fmt.Errorf("failed to update existing hook %d: %w", hook.id, editErr)
		}

		return false, storeHookID(s.conn, target.scope(), target.id(), hookID)
	}

	hookID, err := target.add(ctx, s.webhookURL, s.secret)
	if err != nil {
		return false, fmt.Errorf("failed to register hook: %w", err)
	}

	return true, storeHookID(s.conn, target.scope(), target.id(), hookID)
}

// handleTargetError skips the target on a not-found or permission error,
// and returns any other error.
func (s *hookSync) handleTargetError(target hookTarget, err error) error {
	if !s.skippable(err) {
		return fmt.Errorf("failed to sync %s %d hook: %w", target.scope(), target.id(), err)
	}

	zap.L().Warn("skipping target this app cannot manage hooks on",
		zap.String("scope", string(target.scope())),
		zap.Int64("target_id", target.id()),
		zap.Error(err),
	)

	s.report.Skipped++

	return nil
}

// skippable reports whether err concerns only the target it came from.
func (*hookSync) skippable(err error) bool {
	return gitlabclient.IsNotFound(err) || gitlabclient.IsPermissionError(err)
}

// loadHookID reads the persisted hook ID for one target, or 0 if none.
func loadHookID(conn *gorm.DB, scope db.HookScope, targetID int64) (int64, error) {
	var hook db.RegisteredHook

	err := conn.Where("scope = ? AND target_id = ?", scope, targetID).First(&hook).Error

	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return 0, nil
	case err != nil:
		return 0, fmt.Errorf("failed to load stored %s %d hook id: %w", scope, targetID, err)
	default:
		return hook.HookID, nil
	}
}

// storeHookID persists hookID as the hook currently registered on one
// target, creating the row on first use and overwriting it thereafter.
func storeHookID(conn *gorm.DB, scope db.HookScope, targetID, hookID int64) error {
	record := db.RegisteredHook{Scope: scope, TargetID: targetID}

	err := conn.Where(&db.RegisteredHook{Scope: scope, TargetID: targetID}).
		Attrs(&db.RegisteredHook{HookID: hookID}).
		FirstOrCreate(&record).Error
	if err != nil {
		return fmt.Errorf("failed to persist %s %d hook id: %w", scope, targetID, err)
	}

	if record.HookID != hookID {
		err = conn.Model(&record).Update("hook_id", hookID).Error
		if err != nil {
			return fmt.Errorf("failed to update %s %d hook id: %w", scope, targetID, err)
		}
	}

	return nil
}
