package cmd

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
)

// bindFlags registers the configuration flags as persistent flags, shared
// by the subcommands.
func bindFlags(rootCmd *cobra.Command, cfg *config.Config) {
	flags := rootCmd.PersistentFlags()

	flags.StringVar(&cfg.GitLabURL, "gitlab-url", os.Getenv("GITLAB_URL"), "Base URL of the GitLab instance")
	secretFlag(flags, &cfg.GitLabReadToken, "gitlab-read-token", "GITLAB_READ_TOKEN", "Read-only GitLab token (read_api scope)")
	secretFlag(flags, &cfg.GitLabWriteToken, "gitlab-write-token", "GITLAB_WRITE_TOKEN", "Write-capable GitLab token (api scope), scoped down by role")
	flags.StringVar(&cfg.AchievementsNamespace, "achievements-namespace", os.Getenv("ACHIEVEMENTS_NAMESPACE"), "Full path of the namespace that owns the achievement definitions")
	secretFlag(flags, &cfg.DatabaseDSN, "database-dsn", "DATABASE_DSN", fmt.Sprintf("Database connection string (postgres://, sqlite://, mysql://, or sqlserver://); defaults to %q", config.DefaultDatabaseDSN))
	secretFlag(flags, &cfg.WebhookSecret, "webhook-secret", "WEBHOOK_SECRET", "Secret token used to validate incoming GitLab webhook deliveries")
	flags.StringVar(&cfg.PublicURL, "public-url", os.Getenv("PUBLIC_URL"), "Externally reachable base URL of this app, used for GitLab OAuth redirects")
	flags.StringVar(&cfg.WebhookURL, "webhook-url", os.Getenv("WEBHOOK_URL"), "Base URL GitLab uses to deliver webhooks; defaults to --public-url")
	flags.StringVar(&cfg.ListenAddr, "listen-addr", envOrDefault("LISTEN_ADDR", config.DefaultListenAddr), "Address the HTTP server listens on")
	flags.StringVar(&cfg.MetricsAddr, "metrics-addr", envOrDefault("METRICS_ADDR", config.DefaultMetricsAddr), "Address Prometheus metrics are served on, apart from --listen-addr; \"off\" serves none")
	flags.StringVar(&cfg.LogLevel, "log-level", envOrDefault("LOG_LEVEL", config.DefaultLogLevel), "Log level (debug, info, warn, error)")
	flags.StringVar(&cfg.HookScope, "hook-scope", envOrDefault("HOOK_SCOPE", string(config.DefaultHookScope)), "Which webhooks to register for event ingestion (auto, group, project); auto picks group hooks where the license allows them")
	flags.Float64Var(&cfg.HookRate, "hook-rate", envFloatOrDefault("HOOK_RATE", config.DefaultHookRate), "Groups or projects per second the webhook registration sweep works through")
	flags.StringVar(&cfg.BackfillMode, "backfill", envOrDefault("BACKFILL", string(config.DefaultBackfillMode)), "Whether the server walks the instance's history itself (auto, off, force)")
	flags.StringVar(&cfg.BackfillSince, "backfill-since", os.Getenv("BACKFILL_SINCE"), "How far back the historical backfill reaches, as a date (2006-01-02) or duration (720h); empty walks everything")
	flags.Float64Var(&cfg.BackfillRate, "backfill-rate", envFloatOrDefault("BACKFILL_RATE", config.DefaultBackfillRate), "Requests per second the historical backfill is allowed to issue")
	flags.IntVar(&cfg.BackfillConcurrency, "backfill-concurrency", envIntOrDefault("BACKFILL_CONCURRENCY", config.DefaultBackfillConcurrency), "Projects the historical backfill walks at once, all within --backfill-rate")
	flags.StringVar(&cfg.ReconcileMode, "reconcile", envOrDefault("RECONCILE", string(config.DefaultReconcileMode)), "Whether the server re-reads recent activity on a timer to heal lost webhook deliveries (auto, off)")
	flags.DurationVar(&cfg.ReconcileInterval, "reconcile-interval", envDurationOrDefault("RECONCILE_INTERVAL", config.DefaultReconcileInterval), "How often the reconciliation sync re-reads recent activity")
	flags.DurationVar(&cfg.ReconcileLookback, "reconcile-lookback", envDurationOrDefault("RECONCILE_LOOKBACK", config.DefaultReconcileLookback), "How far back each reconciliation pass reaches; must exceed --reconcile-interval so passes overlap")
	flags.StringVar(&cfg.APIAuth, "api-auth", envOrDefault("API_AUTH", string(config.DefaultAPIAuth)), "What the read API requires of callers (none, gitlab); gitlab verifies a GitLab token on every request")
	flags.StringVar(&cfg.OAuthClientID, "oauth-client-id", os.Getenv("OAUTH_CLIENT_ID"), "Client ID of a hand-registered GitLab OAuth application; empty lets the app register a public one for itself")
	flags.BoolVar(&cfg.ExcludeBots, "exclude-bots", envBoolOrDefault(envExcludeBots, true), "Leave out accounts GitLab flags as bots: access token users, service accounts, GitLab's own bots")
	flags.StringSliceVar(&cfg.ExcludeUsers, "exclude-users", envListOrDefault("EXCLUDE_USERS"), "Usernames or GitLab user IDs to leave out of achievements, comma-separated")
	flags.StringVar(&cfg.ExcludeUsernamePattern, "exclude-username-pattern", os.Getenv("EXCLUDE_USERNAME_PATTERN"), "Regular expression (RE2); users whose username matches are left out of achievements")
	flags.BoolVar(&cfg.AllowOptOut, "allow-opt-out", envBoolOrDefault(envAllowOptOut, true), "Let users leave themselves out through the API (needs --api-auth gitlab)")
	secretFlag(flags, &cfg.OAuthClientSecret, "oauth-client-secret", "OAUTH_CLIENT_SECRET", "Client secret for --oauth-client-id, making it a confidential client; empty means PKCE alone")
	secretFlag(flags, &cfg.SessionSecret, "session-secret", "SESSION_SECRET", "Key for encrypting the GitLab tokens browser sessions hold, at least 32 characters; required when --api-auth is gitlab")
	flags.DurationVar(&cfg.SessionLifetime, "session-lifetime", envDurationOrDefault("SESSION_LIFETIME", config.DefaultSessionLifetime), "How long a browser stays logged in; sessions renew their GitLab token as it runs out")
	flags.DurationVar(&cfg.APIAuthCacheTTL, "api-auth-cache-ttl", envDurationOrDefault("API_AUTH_CACHE_TTL", config.DefaultAPIAuthCacheTTL), "How long a verified GitLab credential is trusted before asking GitLab again (also how long a revoked token keeps working); 0 disables")
	flags.StringVar(&cfg.APIAllowedGroup, "api-allowed-group", os.Getenv("API_ALLOWED_GROUP"), "Full path of a GitLab group; only its members (and instance admins) may use the API")
	flags.StringSliceVar(&cfg.OAuthReturnOrigins, "oauth-return-origins", envListOrDefault("OAUTH_RETURN_ORIGINS"), "Origins besides --public-url's that a login may return to, comma-separated, e.g. https://rankings.example.com")
	flags.StringVar(&cfg.FrontendDir, "frontend-dir", os.Getenv("FRONTEND_DIR"), "Directory of a built static frontend to serve at /, on the same origin as the API")
	flags.StringVar(&cfg.FrontendCSP, "frontend-csp", os.Getenv("FRONTEND_CSP"), "Content Security Policy for --frontend-dir; empty uses the built-in frontend's, \"off\" sends none")
}

// secretFlag registers a credential flag, seeding target from env after
// registration so the value never appears as a default in usage output.
func secretFlag(flags *pflag.FlagSet, target *string, name, env, usage string) {
	flags.StringVar(target, name, "", usage)

	*target = os.Getenv(env)
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}

	return fallback
}

// envFloatOrDefault reads a numeric environment variable, or fallback when
// it is unset or unparsable.
func envFloatOrDefault(key string, fallback float64) float64 {
	parsed, err := strconv.ParseFloat(os.Getenv(key), 64)
	if err != nil {
		return fallback
	}

	return parsed
}

// envIntOrDefault reads an integer environment variable, or fallback when
// it is unset or unparsable.
func envIntOrDefault(key string, fallback int) int {
	parsed, err := strconv.Atoi(os.Getenv(key))
	if err != nil {
		return fallback
	}

	return parsed
}

// The boolean environment variables, named once so that checkBoolEnv
// covers every one envBoolOrDefault reads.
const (
	envExcludeBots = "EXCLUDE_BOTS"
	envAllowOptOut = "ALLOW_OPT_OUT"
)

// envBoolOrDefault reads a boolean environment variable, or fallback when
// it is unset or unparsable. checkBoolEnv reports unparsable values.
func envBoolOrDefault(key string, fallback bool) bool {
	parsed, err := strconv.ParseBool(os.Getenv(key))
	if err != nil {
		return fallback
	}

	return parsed
}

// checkBoolEnv rejects a boolean environment variable that is set to a
// value strconv.ParseBool does not accept.
func checkBoolEnv() error {
	var errs []error

	for _, key := range []string{envExcludeBots, envAllowOptOut} {
		value := os.Getenv(key)
		if value == "" {
			continue
		}

		_, err := strconv.ParseBool(value)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s=%q is not a boolean, use true or false", key, value))
		}
	}

	return errors.Join(errs...)
}

// envListOrDefault returns the environment variable key split on commas,
// with blank entries dropped, or nil when it is unset.
func envListOrDefault(key string) []string {
	var entries []string

	for entry := range strings.SplitSeq(os.Getenv(key), ",") {
		entry = strings.TrimSpace(entry)
		if entry != "" {
			entries = append(entries, entry)
		}
	}

	return entries
}

// envDurationOrDefault reads a duration environment variable, or fallback
// when it is unset or unparsable.
func envDurationOrDefault(key string, fallback time.Duration) time.Duration {
	parsed, err := time.ParseDuration(os.Getenv(key))
	if err != nil {
		return fallback
	}

	return parsed
}
