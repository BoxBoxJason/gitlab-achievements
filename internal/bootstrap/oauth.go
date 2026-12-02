package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"strings"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

const (
	// oauthClientIDStateKey is the db.SyncState key holding the client ID of
	// the self-registered OAuth application.
	oauthClientIDStateKey = "oauth_application_client_id"
	// oauthApplicationName is the self-registered application's name.
	oauthApplicationName = "GitLab Achievements"
)

// oauthApplicationManager is what EnsureOAuthApplication needs from the
// write client, satisfied by *gitlabclient.WriteClient.
type oauthApplicationManager interface {
	ListOAuthApplications(options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlabclient.OAuthApplication, error]
	CreateOAuthApplication(name, redirectURI, scopes string, confidential bool, options ...gitlab.RequestOptionFunc) (*gitlabclient.OAuthApplication, error)
}

// EnsureOAuthApplication returns the client ID of the read API's OAuth
// application, registering a public (secret-less) one if needed. The
// remembered client ID is checked first, then an application with this
// app's redirect URI is searched for, before a new one is registered.
func EnsureOAuthApplication(ctx context.Context, write oauthApplicationManager, conn *gorm.DB, redirectURI string) (string, error) {
	remembered, err := loadOAuthClientID(ctx, conn)
	if err != nil {
		return "", err
	}

	existing, err := findOAuthApplication(ctx, write, remembered, redirectURI)
	if err != nil {
		return "", err
	}

	if existing != nil {
		if existing.ClientID != remembered {
			err = saveOAuthClientID(ctx, conn, existing.ClientID)
			if err != nil {
				return "", err
			}
		}

		zap.L().Info("adopted existing oauth application",
			zap.String("client_id", existing.ClientID),
			zap.String("redirect_uri", existing.CallbackURL),
		)

		return existing.ClientID, nil
	}

	created, err := write.CreateOAuthApplication(oauthApplicationName, redirectURI, gitlabclient.OAuthScopeReadUser, false, gitlab.WithContext(ctx))
	if err != nil {
		return "", fmt.Errorf("failed to register an oauth application for the read api: %w", err)
	}

	err = saveOAuthClientID(ctx, conn, created.ClientID)
	if err != nil {
		return "", err
	}

	zap.L().Info("registered oauth application",
		zap.String("client_id", created.ClientID),
		zap.String("redirect_uri", redirectURI),
	)

	return created.ClientID, nil
}

// findOAuthApplication looks for this app's application on the instance,
// by the remembered client ID, then by redirect URI.
func findOAuthApplication(ctx context.Context, write oauthApplicationManager, rememberedClientID, redirectURI string) (*gitlabclient.OAuthApplication, error) {
	var byRedirectURI *gitlabclient.OAuthApplication

	for app, err := range write.ListOAuthApplications(gitlab.WithContext(ctx)) {
		if err != nil {
			return nil, fmt.Errorf("failed to look for an existing oauth application: %w", err)
		}

		if rememberedClientID != "" && app.ClientID == rememberedClientID {
			return app, nil
		}

		if byRedirectURI == nil && sameRedirectURI(app.CallbackURL, redirectURI) {
			byRedirectURI = app
		}
	}

	return byRedirectURI, nil
}

// sameRedirectURI compares two redirect URIs, ignoring surrounding
// whitespace.
func sameRedirectURI(a, b string) bool {
	return strings.TrimSpace(a) == strings.TrimSpace(b)
}

// loadOAuthClientID reads the remembered client ID, returning "" when
// nothing has been remembered yet.
func loadOAuthClientID(ctx context.Context, conn *gorm.DB) (string, error) {
	var state db.SyncState

	err := conn.WithContext(ctx).Where("key = ?", oauthClientIDStateKey).First(&state).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("failed to load the remembered oauth client id: %w", err)
	}

	return state.Value, nil
}

// saveOAuthClientID remembers which application is this app's.
func saveOAuthClientID(ctx context.Context, conn *gorm.DB, clientID string) error {
	txn := conn.WithContext(ctx)

	var state db.SyncState

	err := txn.Where("key = ?", oauthClientIDStateKey).First(&state).Error

	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		err = txn.Create(&db.SyncState{Key: oauthClientIDStateKey, Value: clientID}).Error
	case err != nil:
		return fmt.Errorf("failed to load the remembered oauth client id: %w", err)
	default:
		state.Value = clientID
		err = txn.Save(&state).Error
	}

	if err != nil {
		return fmt.Errorf("failed to remember the oauth client id: %w", err)
	}

	return nil
}
