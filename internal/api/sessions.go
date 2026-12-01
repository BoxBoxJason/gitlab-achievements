package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

const (
	// sessionIDBytes is the entropy of a session identifier.
	sessionIDBytes = 32
	// pruneInterval is how often expired sessions are swept from the table.
	pruneInterval = time.Hour
)

// errNoSession reports that a session cookie refers to no live session.
var errNoSession = errors.New("no such session")

// sessionTokens are the GitLab credentials a session stands for.
type sessionTokens struct {
	// Expiry is when the access token runs out, zero when GitLab did not
	// say.
	Expiry       time.Time
	AccessToken  string
	RefreshToken string
}

// expiresWithin reports whether the access token runs out within margin.
// A token with no known expiry never does, as far as this app can tell.
func (t sessionTokens) expiresWithin(margin time.Duration) bool {
	return !t.Expiry.IsZero() && time.Until(t.Expiry) < margin
}

// sessions stores browser sessions. The cookie carries a random
// identifier; the table holds its hash and the GitLab tokens, encrypted.
type sessions struct {
	conn   *gorm.DB
	sealer *sealer
	// unsaved holds, by row key, renewed tokens that could not be written
	// back (see update). It is a sync.Map so the zero value is ready.
	unsaved  sync.Map
	lifetime time.Duration
}

// sessionKey is the row key for the identifier a cookie carries.
func sessionKey(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))

	return hex.EncodeToString(sum[:])
}

// create records a new session for tokens and returns its identifier and
// expiry. A session without a refresh token expires with its access token.
func (s *sessions) create(ctx context.Context, tokens sessionTokens) (string, time.Time, error) {
	raw := make([]byte, sessionIDBytes)

	_, err := rand.Read(raw)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("failed to generate a session identifier: %w", err)
	}

	sessionID := base64.RawURLEncoding.EncodeToString(raw)
	key := sessionKey(sessionID)
	expiresAt := time.Now().Add(s.lifetime).UTC()

	if tokens.RefreshToken == "" && !tokens.Expiry.IsZero() && tokens.Expiry.Before(expiresAt) {
		expiresAt = tokens.Expiry.UTC()
	}

	row := db.Session{ID: key, ExpiresAt: expiresAt}

	err = s.sealInto(&row, tokens)
	if err != nil {
		return "", time.Time{}, err
	}

	err = s.conn.WithContext(ctx).Create(&row).Error
	if err != nil {
		return "", time.Time{}, fmt.Errorf("failed to persist session: %w", err)
	}

	return sessionID, expiresAt, nil
}

// load returns the tokens of a live session, or errNoSession. A session
// whose tokens cannot be decrypted is deleted.
func (s *sessions) load(ctx context.Context, sessionID string) (sessionTokens, error) {
	if sessionID == "" {
		return sessionTokens{}, errNoSession
	}

	key := sessionKey(sessionID)

	var row db.Session

	err := s.conn.WithContext(ctx).
		Where("id = ? AND expires_at > ?", key, time.Now().UTC()).
		First(&row).Error

	if errors.Is(err, gorm.ErrRecordNotFound) {
		s.unsaved.Delete(key)

		return sessionTokens{}, errNoSession
	}

	if err != nil {
		return sessionTokens{}, fmt.Errorf("failed to load session: %w", err)
	}

	if held, ok := s.unsaved.Load(key); ok {
		if tokens, isTokens := held.(sessionTokens); isTokens {
			if s.save(ctx, key, tokens) == nil {
				s.unsaved.CompareAndDelete(key, held)
			}

			return tokens, nil
		}
	}

	tokens, err := s.unseal(&row)
	if errors.Is(err, errUnsealable) {
		destroyErr := s.destroy(ctx, sessionID)
		if destroyErr != nil {
			zap.L().Warn("failed to delete an unreadable session", zap.Error(destroyErr))
		}

		return sessionTokens{}, errNoSession
	}

	return tokens, err
}

// update replaces a session's tokens after a refresh. Tokens that fail to
// be written are kept in memory, returned by load and written on its next
// successful call; the error is still returned.
func (s *sessions) update(ctx context.Context, sessionID string, tokens sessionTokens) error {
	key := sessionKey(sessionID)

	err := s.save(ctx, key, tokens)
	if err != nil {
		s.unsaved.Store(key, tokens)

		return err
	}

	s.unsaved.Delete(key)

	return nil
}

// save writes tokens onto the row keyed key.
func (s *sessions) save(ctx context.Context, key string, tokens sessionTokens) error {
	row := db.Session{ID: key}

	err := s.sealInto(&row, tokens)
	if err != nil {
		return err
	}

	err = s.conn.WithContext(ctx).Model(&db.Session{}).Where("id = ?", row.ID).Updates(map[string]any{
		"access_token":     row.AccessToken,
		"refresh_token":    row.RefreshToken,
		"token_expires_at": row.TokenExpiresAt,
	}).Error
	if err != nil {
		return fmt.Errorf("failed to update session: %w", err)
	}

	return nil
}

// destroy deletes one session. A missing session is not an error.
func (s *sessions) destroy(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return nil
	}

	key := sessionKey(sessionID)
	s.unsaved.Delete(key)

	err := s.conn.WithContext(ctx).Where("id = ?", key).Delete(&db.Session{}).Error
	if err != nil {
		return fmt.Errorf("failed to delete session: %w", err)
	}

	return nil
}

// prune deletes expired sessions and returns how many were deleted.
func (s *sessions) prune(ctx context.Context) (int64, error) {
	result := s.conn.WithContext(ctx).
		Where("expires_at <= ?", time.Now().UTC()).
		Delete(&db.Session{})
	if result.Error != nil {
		return 0, fmt.Errorf("failed to prune expired sessions: %w", result.Error)
	}

	return result.RowsAffected, nil
}

// sealInto encrypts tokens onto row, bound to row.ID.
func (s *sessions) sealInto(row *db.Session, tokens sessionTokens) error {
	access, err := s.sealer.seal(tokens.AccessToken, row.ID)
	if err != nil {
		return fmt.Errorf("failed to encrypt session token: %w", err)
	}

	refresh, err := s.sealer.seal(tokens.RefreshToken, row.ID)
	if err != nil {
		return fmt.Errorf("failed to encrypt session token: %w", err)
	}

	row.AccessToken = access
	row.RefreshToken = refresh
	row.TokenExpiresAt = nil

	if !tokens.Expiry.IsZero() {
		expiry := tokens.Expiry.UTC()
		row.TokenExpiresAt = &expiry
	}

	return nil
}

// unseal decrypts the tokens on row.
func (s *sessions) unseal(row *db.Session) (sessionTokens, error) {
	access, err := s.sealer.open(row.AccessToken, row.ID)
	if err != nil {
		return sessionTokens{}, err
	}

	refresh, err := s.sealer.open(row.RefreshToken, row.ID)
	if err != nil {
		return sessionTokens{}, err
	}

	tokens := sessionTokens{AccessToken: access, RefreshToken: refresh}
	if row.TokenExpiresAt != nil {
		tokens.Expiry = *row.TokenExpiresAt
	}

	return tokens, nil
}
