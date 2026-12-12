package config

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"

	"github.com/boxboxjason/gitlab-achievements/internal/origin"
)

// validateAPI checks the read API settings.
func (c *Config) validateAPI() []error {
	var errs []error

	switch c.AuthMode() {
	case APIAuthNone, APIAuthGitLab:
	default:
		errs = append(errs, fmt.Errorf("api-auth must be one of %q or %q, got %q",
			APIAuthNone, APIAuthGitLab, c.APIAuth))
	}

	if strings.TrimSpace(c.OAuthClientSecret) != "" && strings.TrimSpace(c.OAuthClientID) == "" {
		errs = append(errs, errors.New("oauth-client-secret requires oauth-client-id"))
	}

	if strings.TrimSpace(c.OAuthClientID) != "" && c.AuthMode() != APIAuthGitLab {
		errs = append(errs, fmt.Errorf("oauth-client-id has no effect unless api-auth is %q, got %q",
			APIAuthGitLab, c.APIAuth))
	}

	if c.APIAllowedGroup != "" && c.AuthMode() != APIAuthGitLab {
		errs = append(errs, fmt.Errorf("api-allowed-group has no effect unless api-auth is %q, got %q",
			APIAuthGitLab, c.APIAuth))
	}

	return append(errs, c.validateSessions()...)
}

// validateCredentials checks the secrets beyond their being set at all.
func (c *Config) validateCredentials() []error {
	var errs []error

	if strings.TrimSpace(c.WebhookSecret) != "" && len(c.WebhookSecret) < minWebhookSecretLength {
		errs = append(errs, fmt.Errorf("webhook-secret must be at least %d characters; generate one with "+
			"`openssl rand -hex 32`", minWebhookSecretLength))
	}

	if c.GitLabReadToken != "" && c.GitLabReadToken == c.GitLabWriteToken {
		errs = append(errs, errors.New("gitlab-read-token and gitlab-write-token must not be the same credential"))
	}

	// The example configurations ship with this placeholder password. The DSN
	// itself is not quoted, as it holds the password.
	if strings.Contains(c.DatabaseDSN, ":"+placeholderPassword+"@") {
		errs = append(errs, fmt.Errorf("database-dsn still uses the example password %q; set a real one "+
			"(and the same in POSTGRES_PASSWORD when using docker-compose)", placeholderPassword))
	}

	return errs
}

// validateSessions checks the browser session knobs.
func (c *Config) validateSessions() []error {
	var errs []error

	switch {
	case c.SessionSecret == "" && c.AuthMode() == APIAuthGitLab:
		errs = append(errs, fmt.Errorf("session-secret is required when api-auth is %q: it encrypts the GitLab tokens "+
			"browser sessions hold; generate one with `openssl rand -base64 48`", APIAuthGitLab))
	case c.SessionSecret != "" && len(c.SessionSecret) < minSessionSecretLength:
		errs = append(errs, fmt.Errorf("session-secret must be at least %d characters", minSessionSecretLength))
	default:
	}

	if c.SessionLifetime <= 0 {
		errs = append(errs, fmt.Errorf("session-lifetime must be greater than 0, got %v", c.SessionLifetime))
	}

	if c.APIAuthCacheTTL < 0 || c.APIAuthCacheTTL > maxAPIAuthCacheTTL {
		errs = append(errs, fmt.Errorf("api-auth-cache-ttl must be between 0 and %v, got %v", maxAPIAuthCacheTTL, c.APIAuthCacheTTL))
	}

	return append(errs, c.validateReturnOrigins()...)
}

// validateReturnOrigins checks every OAuth return origin is a bare origin.
func (c *Config) validateReturnOrigins() []error {
	var errs []error

	for _, configured := range c.OAuthReturnOrigins {
		if _, ok := origin.Parse(configured); !ok {
			errs = append(errs, fmt.Errorf("oauth-return-origins entries must be origins like https://rankings.example.com, got %q", configured))
		}
	}

	return errs
}

// validateMetrics checks the metrics listener does not share a port with
// the main one.
func (c *Config) validateMetrics() []error {
	if c.MetricsEnabled() && addrsCollide(c.MetricsAddr, c.ListenAddr) {
		return []error{fmt.Errorf("metrics-addr %q must not share a port with listen-addr %q; use %q to disable metrics",
			c.MetricsAddr, c.ListenAddr, MetricsDisabled)}
	}

	return nil
}

// addrsCollide reports whether two listen addresses claim the same port.
// Addresses that do not parse are left for the bind to reject.
func addrsCollide(first, second string) bool {
	firstHost, firstPort, err := net.SplitHostPort(first)
	if err != nil {
		return first == second
	}

	secondHost, secondPort, err := net.SplitHostPort(second)
	if err != nil || firstPort != secondPort {
		return false
	}

	return firstHost == secondHost || bindsEveryInterface(firstHost) || bindsEveryInterface(secondHost)
}

// bindsEveryInterface reports whether a listen address host means every
// interface.
func bindsEveryInterface(host string) bool {
	if host == "" {
		return true
	}

	ip := net.ParseIP(host)

	return ip != nil && ip.IsUnspecified()
}

// validateExclusions checks the username pattern compiles.
func (c *Config) validateExclusions() []error {
	if strings.TrimSpace(c.ExcludeUsernamePattern) == "" {
		return nil
	}

	_, err := regexp.Compile(c.ExcludeUsernamePattern)
	if err != nil {
		return []error{fmt.Errorf("exclude-username-pattern is not a valid regular expression: %w", err)}
	}

	return nil
}

// validateHookScope checks the webhook settings.
func (c *Config) validateHookScope() []error {
	var errs []error

	switch HookScope(c.HookScope) {
	case HookScopeAuto, HookScopeGroup, HookScopeProject:
	default:
		errs = append(errs, fmt.Errorf("hook-scope must be one of %q, %q, or %q, got %q",
			HookScopeAuto, HookScopeGroup, HookScopeProject, c.HookScope))
	}

	if c.HookRate <= 0 {
		errs = append(errs, fmt.Errorf("hook-rate must be greater than 0, got %v", c.HookRate))
	}

	return errs
}

// validateBackfill checks the backfill settings.
func (c *Config) validateBackfill() []error {
	var errs []error

	switch BackfillMode(c.BackfillMode) {
	case BackfillModeAuto, BackfillModeOff, BackfillModeForce:
	default:
		errs = append(errs, fmt.Errorf("backfill must be one of %q, %q, or %q, got %q",
			BackfillModeAuto, BackfillModeOff, BackfillModeForce, c.BackfillMode))
	}

	_, err := c.ParseBackfillSince()
	if err != nil {
		errs = append(errs, err)
	}

	if c.BackfillRate <= 0 {
		errs = append(errs, fmt.Errorf("backfill-rate must be greater than 0, got %v", c.BackfillRate))
	}

	if c.BackfillConcurrency < 1 {
		errs = append(errs, fmt.Errorf("backfill-concurrency must be at least 1, got %d", c.BackfillConcurrency))
	}

	return errs
}

// validateReconcile checks the reconciliation settings. The look-back must
// exceed the interval so consecutive windows overlap.
func (c *Config) validateReconcile() []error {
	var errs []error

	switch ReconcileMode(c.ReconcileMode) {
	case ReconcileModeAuto, ReconcileModeOff:
	default:
		errs = append(errs, fmt.Errorf("reconcile must be one of %q or %q, got %q",
			ReconcileModeAuto, ReconcileModeOff, c.ReconcileMode))
	}

	if c.ReconcileInterval <= 0 {
		errs = append(errs, fmt.Errorf("reconcile-interval must be greater than 0, got %v", c.ReconcileInterval))
	}

	if c.ReconcileLookback <= 0 {
		errs = append(errs, fmt.Errorf("reconcile-lookback must be greater than 0, got %v", c.ReconcileLookback))
	}

	if c.ReconcileInterval > 0 && c.ReconcileLookback > 0 && c.ReconcileLookback <= c.ReconcileInterval {
		errs = append(errs, fmt.Errorf(
			"reconcile-lookback (%v) must be greater than reconcile-interval (%v), so consecutive passes overlap",
			c.ReconcileLookback, c.ReconcileInterval))
	}

	return errs
}
