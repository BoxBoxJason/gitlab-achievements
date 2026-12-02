package config

import (
	"strings"
	"testing"
	"time"
)

func TestValidate_DefaultsAPIAuthToNone(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.APIAuth = ""

	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if cfg.AuthMode() != APIAuthNone {
		t.Errorf("expected the read API to default to unauthenticated, got %q", cfg.APIAuth)
	}
}

func TestValidate_AcceptsEveryAPIAuthMode(t *testing.T) {
	t.Parallel()

	for _, mode := range []APIAuth{APIAuthNone, APIAuthGitLab} {
		cfg := validConfig()
		cfg.APIAuth = string(mode)

		if err := cfg.Validate(); err != nil {
			t.Errorf("mode %q: expected no error, got: %v", mode, err)
		}
	}
}

func TestValidate_NoSessionSecretNeededWithoutAuthentication(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.APIAuth = string(APIAuthNone)
	cfg.SessionSecret = ""

	if err := cfg.Validate(); err != nil {
		t.Errorf("expected no error, got: %v", err)
	}
}

func TestValidate_RejectsAnUnknownAPIAuthMode(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.APIAuth = "sometimes"

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected an unknown api auth mode to be rejected")
	}

	if !strings.Contains(err.Error(), "api-auth") {
		t.Errorf("expected the error to name the flag, got: %v", err)
	}
}

func TestValidate_RejectsAnOAuthSecretWithoutAClientID(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.APIAuth = string(APIAuthGitLab)
	cfg.OAuthClientSecret = "s3cret"

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected a secret without a client id to be rejected")
	}

	if !strings.Contains(err.Error(), "oauth-client-id") {
		t.Errorf("expected the error to name the missing flag, got: %v", err)
	}
}

func TestValidate_RejectsAnOAuthClientIDWithAuthenticationOff(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.APIAuth = string(APIAuthNone)
	cfg.OAuthClientID = "client-id"

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected a client id with no authentication to be rejected")
	}

	if !strings.Contains(err.Error(), "api-auth") {
		t.Errorf("expected the error to explain the dependency, got: %v", err)
	}
}

func TestValidate_AcceptsAConfidentialOAuthClient(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.APIAuth = string(APIAuthGitLab)
	cfg.OAuthClientID = "client-id"
	cfg.OAuthClientSecret = "s3cret"

	if err := cfg.Validate(); err != nil {
		t.Errorf("expected no error, got: %v", err)
	}
}

func TestValidate_SessionAndOAuthSettings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		mutate func(*Config)
		name   string
		want   string
	}{
		{name: "short session secret", mutate: func(c *Config) { c.SessionSecret = "too-short" }, want: "session-secret"},
		{name: "gitlab auth without session secret", mutate: func(c *Config) {
			c.APIAuth = string(APIAuthGitLab)
			c.SessionSecret = ""
		}, want: "session-secret is required"},
		{name: "negative cache ttl", mutate: func(c *Config) { c.APIAuthCacheTTL = -time.Second }, want: "api-auth-cache-ttl"},
		{name: "huge cache ttl", mutate: func(c *Config) { c.APIAuthCacheTTL = 48 * time.Hour }, want: "api-auth-cache-ttl"},
		{name: "negative lifetime", mutate: func(c *Config) { c.SessionLifetime = -time.Hour }, want: "session-lifetime"},
		{name: "zero lifetime", mutate: func(c *Config) { c.SessionLifetime = 0 }, want: "session-lifetime"},
		{name: "origin with a fragment", mutate: func(c *Config) { c.OAuthReturnOrigins = []string{"https://rankings.example.com#top"} }, want: "oauth-return-origins"},
		{name: "origin with a path", mutate: func(c *Config) { c.OAuthReturnOrigins = []string{"https://rankings.example.com/app"} }, want: "oauth-return-origins"},
		{name: "origin without scheme", mutate: func(c *Config) { c.OAuthReturnOrigins = []string{"rankings.example.com"} }, want: "oauth-return-origins"},
		{name: "allowed group without auth", mutate: func(c *Config) { c.APIAllowedGroup = "engineering" }, want: "api-allowed-group"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			cfg := validConfig()
			test.mutate(cfg)

			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected an error naming %q, got %v", test.want, err)
			}
		})
	}
}

func TestValidate_AcceptsAFullyConfiguredSignIn(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.APIAuth = string(APIAuthGitLab)
	cfg.APIAllowedGroup = "engineering"
	cfg.SessionSecret = strings.Repeat("s", 32)
	cfg.APIAuthCacheTTL = 30 * time.Second
	cfg.OAuthReturnOrigins = []string{"https://rankings.example.com", "http://localhost:5173/"}

	err := cfg.Validate()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
