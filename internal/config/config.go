// Package config loads and validates the application's runtime configuration.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultListenAddr is used when no listen address is configured.
	DefaultListenAddr = ":8080"
	// DefaultMetricsAddr is where Prometheus metrics are served when no
	// address is configured.
	DefaultMetricsAddr = ":9464"
	// DefaultSessionLifetime is how long a browser stays logged in when no
	// lifetime is configured.
	DefaultSessionLifetime = 7 * 24 * time.Hour
	// DefaultAPIAuthCacheTTL is how long a verified credential is trusted
	// without asking GitLab again, when nothing is configured.
	DefaultAPIAuthCacheTTL = time.Minute
	// maxAPIAuthCacheTTL caps APIAuthCacheTTL.
	maxAPIAuthCacheTTL = time.Hour
	// minSessionSecretLength is the shortest session secret accepted.
	minSessionSecretLength = 32
	// placeholderPassword is the database password the example
	// configurations ship with.
	placeholderPassword = "CHANGEME"
	// minWebhookSecretLength is the shortest webhook secret accepted.
	minWebhookSecretLength = 32
	// FrontendCSPDisabled is the frontend-csp value that sends no Content
	// Security Policy with FRONTEND_DIR.
	FrontendCSPDisabled = "off"
	// MetricsDisabled is the metrics-addr value that serves no metrics.
	MetricsDisabled = "off"
	// DefaultLogLevel is used when no log level is configured.
	DefaultLogLevel = "info"
	// DefaultBackfillRate is the backfill's request-per-second cap when none is
	// configured.
	DefaultBackfillRate = 5.0
	// DefaultBackfillConcurrency is how many projects the backfill walks at
	// once when none is configured.
	DefaultBackfillConcurrency = 4
	// DefaultHookRate is the webhook sweep's request-per-second cap when none
	// is configured.
	DefaultHookRate = 20.0
	// DefaultReconcileInterval is how often the reconciliation sync runs when
	// no interval is configured.
	DefaultReconcileInterval = 24 * time.Hour
	// DefaultReconcileLookback is how far back each reconciliation pass reaches
	// when no window is configured. It is twice DefaultReconcileInterval, so
	// consecutive windows overlap.
	DefaultReconcileLookback = 48 * time.Hour
	// DefaultDatabaseDSN is used when no database DSN is configured.
	DefaultDatabaseDSN = "sqlite:///var/lib/gitlab-achievements/data.db"
	// backfillSinceDateLayout is the date format --backfill-since accepts.
	backfillSinceDateLayout = time.DateOnly
)

// ReconcileMode selects whether the serving process runs the periodic
// reconciliation sync itself.
type ReconcileMode string

const (
	// ReconcileModeAuto runs the reconciliation sync on a timer in the serving
	// process once the backfill has finished.
	ReconcileModeAuto ReconcileMode = "auto"
	// ReconcileModeOff leaves reconciliation to an external scheduler running
	// `gitlab-achievements reconcile`.
	ReconcileModeOff ReconcileMode = "off"
	// DefaultReconcileMode is used when no mode is configured.
	DefaultReconcileMode = ReconcileModeAuto
)

// APIAuth selects what the read API requires of its callers.
type APIAuth string

const (
	// APIAuthNone serves the read API without authentication.
	APIAuthNone APIAuth = "none"
	// APIAuthGitLab requires callers to present a GitLab personal access token
	// or an OAuth access token from the configured application.
	APIAuthGitLab APIAuth = "gitlab"
	// DefaultAPIAuth is used when no mode is configured.
	DefaultAPIAuth = APIAuthNone
)

// BackfillMode selects whether the serving process runs the historical
// backfill itself.
type BackfillMode string

const (
	// BackfillModeAuto runs the backfill once, in the background, after
	// bootstrap, resuming an interrupted walk.
	BackfillModeAuto BackfillMode = "auto"
	// BackfillModeOff leaves the backfill to `gitlab-achievements backfill`.
	BackfillModeOff BackfillMode = "off"
	// BackfillModeForce walks history again on every start, ignoring the
	// completion watermark.
	BackfillModeForce BackfillMode = "force"
	// DefaultBackfillMode is used when no mode is configured.
	DefaultBackfillMode = BackfillModeAuto
)

// HookScope selects which kind of webhook this app registers to receive
// live activity.
type HookScope string

const (
	// HookScopeAuto uses group hooks when the license allows them, project
	// hooks otherwise.
	HookScopeAuto HookScope = "auto"
	// HookScopeGroup registers one webhook per top-level group. It requires a
	// Premium or Ultimate license.
	HookScopeGroup HookScope = "group"
	// HookScopeProject registers one webhook per project.
	HookScopeProject HookScope = "project"
	// DefaultHookScope is used when no scope is configured.
	DefaultHookScope = HookScopeAuto
)

// Config holds the application's runtime configuration.
type Config struct {
	GitLabURL             string
	GitLabReadToken       string
	GitLabWriteToken      string
	AchievementsNamespace string
	DatabaseDSN           string
	WebhookSecret         string
	// PublicURL is the externally reachable base URL this app is deployed
	// at, used for OAuth redirects and browser sessions.
	PublicURL string
	// WebhookURL is the base URL GitLab uses to deliver webhooks. It defaults
	// to PublicURL.
	WebhookURL string
	ListenAddr string
	// MetricsAddr is the address Prometheus metrics are served on, apart
	// from ListenAddr, or MetricsDisabled to serve none.
	MetricsAddr string
	LogLevel    string
	// HookScope selects which kind of webhook is registered; see HookScope's
	// constants.
	HookScope string
	// APIAuth selects what the read API requires of its callers; see
	// APIAuth's constants.
	APIAuth string
	// OAuthClientID and OAuthClientSecret identify a hand-registered OAuth
	// application. Left empty with APIAuth set to gitlab, the app registers a
	// public application itself. A secret makes the app a confidential client.
	OAuthClientID     string
	OAuthClientSecret string
	// SessionSecret keys the encryption of the GitLab tokens browser sessions
	// hold. It is required with GitLab authentication.
	SessionSecret string
	// APIAllowedGroup restricts the API to members of one GitLab group (full
	// path, inherited membership included) and instance admins.
	APIAllowedGroup string
	// FrontendDir is a directory of built static files served at "/".
	FrontendDir string
	// FrontendCSP is the Content Security Policy for FrontendDir: empty for the
	// built-in frontend's, FrontendCSPDisabled for none.
	FrontendCSP string
	// BackfillMode selects whether the serving process walks the
	// instance's history itself; see BackfillMode's constants.
	BackfillMode string
	// ReconcileMode selects whether the serving process runs the periodic
	// reconciliation sync itself; see ReconcileMode's constants.
	ReconcileMode string
	// BackfillSince bounds how far back the backfill reaches, as a date
	// ("2024-01-01") or a duration back from now ("720h"). Empty walks the full
	// history.
	BackfillSince string
	// ExcludeUsernamePattern is a regular expression (RE2 syntax); users
	// whose username matches it are left out of achievements.
	ExcludeUsernamePattern string
	// OAuthReturnOrigins are origins besides PublicURL's that the login flow
	// may send a browser back to.
	OAuthReturnOrigins []string
	// ExcludeUsers lists accounts left out of achievements, each a username
	// or a numeric GitLab user ID.
	ExcludeUsers []string
	// BackfillRate caps the backfill's requests per second.
	BackfillRate float64
	// BackfillConcurrency is how many projects the backfill walks at once.
	BackfillConcurrency int
	// HookRate caps the webhook sweep's targets per second.
	HookRate float64
	// SessionLifetime is how long a browser stays logged in.
	SessionLifetime time.Duration
	// APIAuthCacheTTL is how long a verified credential is trusted without
	// asking GitLab again; 0 disables the cache.
	APIAuthCacheTTL time.Duration
	// ReconcileInterval is how often the reconciliation sync re-reads
	// recent activity, as a Go duration.
	ReconcileInterval time.Duration
	// ReconcileLookback is how far back each reconciliation pass reaches. It
	// must exceed ReconcileInterval.
	ReconcileLookback time.Duration
	// ExcludeBots excludes the accounts GitLab flags as bots.
	ExcludeBots bool
	// AllowOptOut lets users opt out through the API. It requires APIAuth set
	// to gitlab.
	AllowOptOut bool
}

// Validate applies defaults and checks the configuration, reporting every
// problem found.
func (c *Config) Validate() error {
	c.applyDefaults()

	var errs []error

	for _, f := range c.requiredFields() {
		if strings.TrimSpace(f.value) == "" {
			errs = append(errs, fmt.Errorf("%s is required", f.name))
		}
	}

	for _, urlField := range c.urlFields() {
		if strings.TrimSpace(urlField.value) == "" {
			continue
		}

		parsed, err := url.ParseRequestURI(urlField.value)
		if err != nil || parsed.Host == "" {
			errs = append(errs, fmt.Errorf("%s is not a valid absolute URL: %q", urlField.name, urlField.value))
		}
	}

	errs = append(errs, c.validateCredentials()...)
	errs = append(errs, c.validateHookScope()...)
	errs = append(errs, c.validateBackfill()...)
	errs = append(errs, c.validateReconcile()...)
	errs = append(errs, c.validateAPI()...)
	errs = append(errs, c.validateMetrics()...)
	errs = append(errs, c.validateExclusions()...)

	return errors.Join(errs...)
}

// AuthMode returns the configured read-API authentication mode.
func (c *Config) AuthMode() APIAuth {
	return APIAuth(c.APIAuth)
}

// InsecureURLs names the URL settings that use plain http.
func (c *Config) InsecureURLs() []string {
	var insecure []string

	for _, field := range c.urlFields() {
		parsed, err := url.Parse(field.value)
		if err == nil && strings.EqualFold(parsed.Scheme, "http") {
			insecure = append(insecure, field.name)
		}
	}

	return insecure
}

// MetricsEnabled reports whether a metrics listener should be started.
func (c *Config) MetricsEnabled() bool {
	return c.MetricsAddr != MetricsDisabled
}

// ParseBackfillSince resolves BackfillSince into the earliest moment the
// backfill should reach, or the zero time when it is empty.
func (c *Config) ParseBackfillSince() (time.Time, error) {
	raw := strings.TrimSpace(c.BackfillSince)
	if raw == "" {
		return time.Time{}, nil
	}

	date, err := time.Parse(backfillSinceDateLayout, raw)
	if err == nil {
		return date.UTC(), nil
	}

	window, err := time.ParseDuration(raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("backfill-since must be a date (2006-01-02) or a duration (720h), got %q", raw)
	}

	if window <= 0 {
		return time.Time{}, fmt.Errorf("backfill-since duration must be positive, got %q", raw)
	}

	return time.Now().UTC().Add(-window), nil
}
