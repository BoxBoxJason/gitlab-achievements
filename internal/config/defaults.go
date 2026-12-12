package config

import (
	"strings"
)

// applyDefaults fills in unset settings.
func (c *Config) applyDefaults() {
	if strings.TrimSpace(c.ListenAddr) == "" {
		c.ListenAddr = DefaultListenAddr
	}

	if strings.TrimSpace(c.LogLevel) == "" {
		c.LogLevel = DefaultLogLevel
	}

	if strings.TrimSpace(c.MetricsAddr) == "" {
		c.MetricsAddr = DefaultMetricsAddr
	}

	if strings.TrimSpace(c.HookScope) == "" {
		c.HookScope = string(DefaultHookScope)
	}

	if strings.TrimSpace(c.DatabaseDSN) == "" {
		c.DatabaseDSN = DefaultDatabaseDSN
	}

	if c.HookRate == 0 {
		c.HookRate = DefaultHookRate
	}

	c.applyBackfillDefaults()
	c.applyReconcileDefaults()
	c.applyAPIDefaults()

	// Trailing slashes are stripped so paths can be appended.
	c.PublicURL = strings.TrimRight(c.PublicURL, "/")
	if strings.TrimSpace(c.WebhookURL) == "" {
		c.WebhookURL = c.PublicURL
	}

	c.WebhookURL = strings.TrimRight(c.WebhookURL, "/")
}

// applyBackfillDefaults fills in the backfill defaults.
func (c *Config) applyBackfillDefaults() {
	if strings.TrimSpace(c.BackfillMode) == "" {
		c.BackfillMode = string(DefaultBackfillMode)
	}

	if c.BackfillRate == 0 {
		c.BackfillRate = DefaultBackfillRate
	}

	if c.BackfillConcurrency == 0 {
		c.BackfillConcurrency = DefaultBackfillConcurrency
	}
}

// applyReconcileDefaults fills in the reconciliation defaults.
func (c *Config) applyReconcileDefaults() {
	if strings.TrimSpace(c.ReconcileMode) == "" {
		c.ReconcileMode = string(DefaultReconcileMode)
	}

	if c.ReconcileInterval == 0 {
		c.ReconcileInterval = DefaultReconcileInterval
	}

	if c.ReconcileLookback == 0 {
		c.ReconcileLookback = DefaultReconcileLookback
	}
}

// applyAPIDefaults fills in the read API defaults. A zero SessionLifetime
// is left for validation to refuse.
func (c *Config) applyAPIDefaults() {
	if strings.TrimSpace(c.APIAuth) == "" {
		c.APIAuth = string(DefaultAPIAuth)
	}

	c.APIAllowedGroup = strings.TrimSpace(c.APIAllowedGroup)
}

// requiredField is a named setting value.
type requiredField struct {
	name  string
	value string
}

// urlFields are the settings that hold absolute URLs.
func (c *Config) urlFields() []requiredField {
	return []requiredField{
		{"gitlab-url", c.GitLabURL},
		{"public-url", c.PublicURL},
		{"webhook-url", c.WebhookURL},
	}
}

// requiredFields are the settings that must be set.
func (c *Config) requiredFields() []requiredField {
	return []requiredField{
		{"gitlab-url", c.GitLabURL},
		{"gitlab-read-token", c.GitLabReadToken},
		{"gitlab-write-token", c.GitLabWriteToken},
		{"achievements-namespace", c.AchievementsNamespace},
		{"webhook-secret", c.WebhookSecret},
		{"public-url", c.PublicURL},
	}
}
