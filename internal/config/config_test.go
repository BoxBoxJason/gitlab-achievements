package config

import (
	"strings"
	"testing"
)

func validConfig() *Config {
	return &Config{
		GitLabURL:             "https://gitlab.example.com",
		GitLabReadToken:       "read-token",
		GitLabWriteToken:      "write-token",
		AchievementsNamespace: "achievements",
		DatabaseDSN:           "postgres://user:pass@localhost:5432/achievements",
		WebhookSecret:         strings.Repeat("w", minWebhookSecretLength),
		PublicURL:             "https://achievements.example.com",
		SessionLifetime:       DefaultSessionLifetime,
		SessionSecret:         strings.Repeat("k", minSessionSecretLength),
	}
}

func TestValidate_Valid(t *testing.T) {
	t.Parallel()

	cfg := validConfig()

	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if cfg.ListenAddr != DefaultListenAddr {
		t.Errorf("expected default listen addr %q, got %q", DefaultListenAddr, cfg.ListenAddr)
	}

	if cfg.LogLevel != DefaultLogLevel {
		t.Errorf("expected default log level %q, got %q", DefaultLogLevel, cfg.LogLevel)
	}
}

func TestValidate_DefaultsDatabaseDSNToSQLite(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.DatabaseDSN = ""

	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if cfg.DatabaseDSN != DefaultDatabaseDSN {
		t.Errorf("expected the dsn to default to %q, got %q", DefaultDatabaseDSN, cfg.DatabaseDSN)
	}
}

func TestValidate_MissingRequiredFields(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{"missing gitlab-url", func(c *Config) { c.GitLabURL = "" }, "gitlab-url is required"},
		{"missing gitlab-read-token", func(c *Config) { c.GitLabReadToken = "" }, "gitlab-read-token is required"},
		{"missing gitlab-write-token", func(c *Config) { c.GitLabWriteToken = "" }, "gitlab-write-token is required"},
		{"missing achievements-namespace", func(c *Config) { c.AchievementsNamespace = "" }, "achievements-namespace is required"},
		{"missing webhook-secret", func(c *Config) { c.WebhookSecret = "" }, "webhook-secret is required"},
		{"missing public-url", func(c *Config) { c.PublicURL = "" }, "public-url is required"},
		{"blank gitlab-url (whitespace only)", func(c *Config) { c.GitLabURL = "   " }, "gitlab-url is required"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := validConfig()
			tc.mutate(cfg)

			err := cfg.Validate()
			if err == nil {
				t.Fatal("expected an error, got nil")
			}

			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("expected error to contain %q, got: %v", tc.wantErr, err)
			}
		})
	}
}

func TestValidate_InvalidURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{"invalid gitlab-url", func(c *Config) { c.GitLabURL = "not-a-url" }, `gitlab-url is not a valid absolute URL: "not-a-url"`},
		{"invalid public-url", func(c *Config) { c.PublicURL = "not-a-url" }, `public-url is not a valid absolute URL: "not-a-url"`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := validConfig()
			tc.mutate(cfg)

			err := cfg.Validate()
			if err == nil {
				t.Fatal("expected an error, got nil")
			}

			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("expected error to contain %q, got: %v", tc.wantErr, err)
			}
		})
	}
}

func TestValidate_StripsTrailingSlashFromPublicURL(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.PublicURL = "https://achievements.example.com///"

	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if cfg.PublicURL != "https://achievements.example.com" {
		t.Errorf("expected trailing slashes to be stripped, got %q", cfg.PublicURL)
	}
}

func TestValidate_DefaultsWebhookURLToPublicURL(t *testing.T) {
	t.Parallel()

	cfg := validConfig()

	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if cfg.WebhookURL != cfg.PublicURL {
		t.Errorf("expected webhook URL to default to public URL, got %q", cfg.WebhookURL)
	}
}

func TestValidate_StripsTrailingSlashFromWebhookURL(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.WebhookURL = "http://achievements.svc.cluster.local:8080///"

	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if cfg.WebhookURL != "http://achievements.svc.cluster.local:8080" {
		t.Errorf("expected trailing slashes to be stripped, got %q", cfg.WebhookURL)
	}
}

func TestValidate_ShortWebhookSecret(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.WebhookSecret = strings.Repeat("w", minWebhookSecretLength-1)

	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "webhook-secret must be at least") {
		t.Fatalf("expected a short webhook secret to be refused, got: %v", err)
	}
}

func TestInsecureURLs(t *testing.T) {
	t.Parallel()

	cfg := validConfig()

	if got := cfg.InsecureURLs(); len(got) != 0 {
		t.Errorf("expected https URLs to pass, got %v", got)
	}

	cfg.PublicURL = "http://achievements.svc.cluster.local:8080"

	if got := cfg.InsecureURLs(); len(got) != 1 || got[0] != "public-url" {
		t.Errorf("expected public-url to be flagged, got %v", got)
	}

	cfg.WebhookURL = "http://achievements-webhook.svc.cluster.local:8080"
	if got := cfg.InsecureURLs(); len(got) != 2 || got[1] != "webhook-url" {
		t.Errorf("expected webhook-url to be flagged too, got %v", got)
	}
}

func TestValidate_RefusesTheExamplePassword(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.DatabaseDSN = "postgres://achievements:CHANGEME@db:5432/achievements?sslmode=disable"

	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "example password") {
		t.Fatalf("expected the example password to be refused, got: %v", err)
	}
}

func TestValidate_SameReadAndWriteToken(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.GitLabWriteToken = cfg.GitLabReadToken

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected an error when read and write tokens are identical, got nil")
	}

	if !strings.Contains(err.Error(), "must not be the same credential") {
		t.Errorf("expected error to mention identical credentials, got: %v", err)
	}
}

func TestValidate_AggregatesAllErrors(t *testing.T) {
	t.Parallel()

	cfg := &Config{}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected an error for an empty config, got nil")
	}

	for _, f := range cfg.requiredFields() {
		if !strings.Contains(err.Error(), f.name+" is required") {
			t.Errorf("expected aggregated error to mention %q, got: %v", f.name, err)
		}
	}
}
