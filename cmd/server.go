package cmd

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"sync"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/api"
	"github.com/boxboxjason/gitlab-achievements/internal/bootstrap"
	"github.com/boxboxjason/gitlab-achievements/internal/config"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/exclusion"
	"github.com/boxboxjason/gitlab-achievements/internal/frontend"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
	"github.com/boxboxjason/gitlab-achievements/internal/httpserver"
	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
	"github.com/boxboxjason/gitlab-achievements/internal/origin"
	"github.com/boxboxjason/gitlab-achievements/internal/webhook"
	"github.com/boxboxjason/gitlab-achievements/web"
)

// buildAPI builds the read API. With GitLab authentication, it resolves
// the OAuth application, registering one when no client ID is configured.
func buildAPI(
	ctx context.Context,
	cfg *config.Config,
	conn *gorm.DB,
	readClient *gitlabclient.ReadClient,
	writeClient *gitlabclient.WriteClient,
	filter *exclusion.Filter,
) (*api.API, error) {
	opts := api.Options{
		Exclusions:       filter,
		SessionSecret:    cfg.SessionSecret,
		SessionLifetime:  cfg.SessionLifetime,
		IdentityCacheTTL: cfg.APIAuthCacheTTL,
		Instance:         api.Instance{GitLabURL: cfg.GitLabURL, Version: resolveVersion()},
	}

	if cfg.AuthMode() != config.APIAuthGitLab {
		zap.L().Info("read api is unauthenticated", zap.String("api_auth", cfg.APIAuth))

		return newAPI(conn, &opts)
	}

	// The verifier needs the application first: it refuses OAuth tokens any
	// other application was issued.
	clientID := cfg.OAuthClientID
	if clientID == "" {
		var err error

		clientID, err = bootstrap.EnsureOAuthApplication(ctx, writeClient, conn, cfg.PublicURL+api.CallbackPath)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve the oauth application for the read api: %w", err)
		}
	}

	verifier, err := gitlabclient.NewTokenVerifier(cfg.GitLabURL, clientID)
	if err != nil {
		return nil, fmt.Errorf("failed to build gitlab token verifier: %w", err)
	}

	opts.Verifier = verifier

	if cfg.APIAllowedGroup != "" {
		opts.IsMember, err = membershipChecker(ctx, readClient, cfg.APIAllowedGroup)
		if err != nil {
			return nil, err
		}
	}

	opts.OAuth = oauthOptions(cfg, clientID)

	zap.L().Info("read api requires a gitlab credential",
		zap.String("oauth_client_id", clientID),
		zap.Bool("confidential_client", cfg.OAuthClientSecret != ""),
		zap.String("allowed_group", cfg.APIAllowedGroup),
		zap.Duration("identity_cache_ttl", cfg.APIAuthCacheTTL),
		zap.Duration("session_lifetime", cfg.SessionLifetime),
	)

	return newAPI(conn, &opts)
}

// oauthOptions configures the login flow through the OAuth application
// clientID names.
func oauthOptions(cfg *config.Config, clientID string) *api.OAuthOptions {
	return &api.OAuthOptions{
		GitLabURL:     cfg.GitLabURL,
		PublicURL:     cfg.PublicURL,
		ClientID:      clientID,
		ClientSecret:  cfg.OAuthClientSecret,
		ReturnOrigins: cfg.OAuthReturnOrigins,
		Landing:       loginLanding(cfg),
	}
}

// loginLanding returns where a login without return_to lands: "/" for a
// FRONTEND_DIR frontend, the user's page for the built-in one, or nil when
// there is no frontend.
func loginLanding(cfg *config.Config) func(username string) string {
	switch {
	case cfg.FrontendDir != "":
		return func(string) string { return "/" }
	case frontend.HasIndex(web.Dist()):
		return func(username string) string { return "/users/" + url.PathEscape(username) }
	default:
		return nil
	}
}

// membershipChecker restricts the API to group's members. A group that
// does not exist or is not visible fails the start.
func membershipChecker(ctx context.Context, readClient *gitlabclient.ReadClient, group string) (api.MembershipChecker, error) {
	_, err := readClient.GetGroup(group, nil, gitlab.WithContext(ctx))
	if gitlabclient.IsNotFound(err) {
		return nil, fmt.Errorf("api-allowed-group %q does not exist or is not visible to the read token", group)
	}

	if err != nil {
		zap.L().Warn("could not check that api-allowed-group exists", zap.String("group", group), zap.Error(err))
	}

	return func(ctx context.Context, gitlabUserID int64) (bool, error) {
		return readClient.IsGroupMember(ctx, group, gitlabUserID)
	}, nil
}

// newAPI builds the API, wrapping its construction error.
func newAPI(conn *gorm.DB, opts *api.Options) (*api.API, error) {
	readAPI, err := api.New(conn, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to build the read api: %w", err)
	}

	return readAPI, nil
}

// buildServer builds the HTTP server serving webhook ingestion, the read
// API and the frontend, and starts session pruning.
func buildServer(
	ctx context.Context,
	jobs *sync.WaitGroup,
	deps *serverDeps,
	queue *webhook.Queue,
	filter *exclusion.Filter,
) (*http.Server, error) {
	readAPI, err := buildAPI(ctx, deps.cfg, deps.conn, deps.readClient, deps.writeClient, filter)
	if err != nil {
		return nil, err
	}

	site, err := buildFrontend(deps.cfg)
	if err != nil {
		return nil, err
	}

	startSessionPruning(ctx, jobs, deps.cfg, readAPI)

	readClient := deps.readClient
	receiver := webhook.NewReceiver(deps.cfg.WebhookSecret, queue, webhook.WithDiscussions(readClient), webhook.WithReleases(readClient),
		webhook.WithEvents(readClient),
		webhook.WithPipelineHistory(readClient), webhook.WithAuthorship(eventsapi.NewCounter(deps.writeClient, readClient)))

	return newHTTPServer(deps.cfg, deps.sqlDB, readClient, receiver, readAPI, site), nil
}

// buildFrontend returns the FRONTEND_DIR frontend when set, else the
// built-in one, or nil for a binary built without it.
func buildFrontend(cfg *config.Config) (http.Handler, error) {
	if cfg.FrontendDir != "" {
		site, err := frontend.Handler(cfg.FrontendDir, frontend.Options{ContentSecurityPolicy: frontendDirPolicy(cfg)})
		if err != nil {
			return nil, fmt.Errorf("failed to serve the frontend: %w", err)
		}

		zap.L().Info("serving frontend", zap.String("dir", cfg.FrontendDir))

		return site, nil
	}

	if !frontend.HasIndex(web.Dist()) {
		zap.L().Info("this binary was built without its frontend; serving the api alone")

		return nil, nil //nolint:nilnil // no frontend is a valid configuration, not an error
	}

	site, err := frontend.HandlerFS(web.Dist(), frontend.Options{
		ContentSecurityPolicy: builtinPolicy(cfg.GitLabURL),
		ImmutableDir:          "assets",
	})
	if err != nil {
		return nil, fmt.Errorf("failed to serve the built-in frontend: %w", err)
	}

	zap.L().Info("serving the built-in frontend")

	return site, nil
}

// frontendDirPolicy is the Content Security Policy for FRONTEND_DIR:
// FRONTEND_CSP, none when it is "off", or the built-in frontend's when
// empty.
func frontendDirPolicy(cfg *config.Config) string {
	switch cfg.FrontendCSP {
	case "":
		return builtinPolicy(cfg.GitLabURL)
	case config.FrontendCSPDisabled:
		return ""
	default:
		return cfg.FrontendCSP
	}
}

// builtinPolicy is the built-in frontend's Content Security Policy. Images
// may also come from the GitLab instance and any https source.
func builtinPolicy(gitlabURL string) string {
	images := "'self' data: https:"
	if instance, ok := origin.Of(gitlabURL); ok {
		images += " " + instance
	}

	return "default-src 'self'; img-src " + images + "; object-src 'none'; " +
		"base-uri 'self'; form-action 'self'; frame-ancestors 'none'"
}

// newHTTPServer builds the *http.Server serving the probes, webhook
// ingestion, the read API, the OAuth routes and the frontend.
func newHTTPServer(cfg *config.Config, sqlDB *sql.DB, readClient *gitlabclient.ReadClient, receiver http.Handler, readAPI *api.API, site http.Handler) *http.Server {
	srv := httpserver.New(
		func(ctx context.Context) error {
			return sqlDB.PingContext(ctx)
		},
		httpserver.Cached(func(ctx context.Context) error {
			err := readClient.Authenticate(gitlab.WithContext(ctx))
			if err != nil {
				return fmt.Errorf("gitlab readiness check failed: %w", err)
			}

			return nil
		}, readinessGitLabCheckTTL),
		func(reason string, err error) {
			zap.L().Warn(reason, zap.Error(err))
		},
	)
	srv.MountWebhook(receiver)

	srv.Mount(api.PathPrefix, readAPI.Handler())
	srv.Mount(api.OAuthPathPrefix, readAPI.Handler())

	// The frontend serves every path no other route matches.
	if site != nil {
		srv.Mount("/", site)
	}

	srv.SetReady(true)

	return &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           metrics.Middleware(srv.Handler()),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
}
