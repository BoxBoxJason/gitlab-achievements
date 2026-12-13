package config

import (
	"strings"
	"testing"
	"time"
)

func TestValidate_AppliesBackfillDefaults(t *testing.T) {
	t.Parallel()

	cfg := validConfig()

	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if cfg.BackfillMode != string(DefaultBackfillMode) {
		t.Errorf("expected default backfill mode %q, got %q", DefaultBackfillMode, cfg.BackfillMode)
	}

	if cfg.BackfillRate != DefaultBackfillRate {
		t.Errorf("expected default backfill rate %v, got %v", DefaultBackfillRate, cfg.BackfillRate)
	}

	if cfg.BackfillConcurrency != DefaultBackfillConcurrency {
		t.Errorf("expected default backfill concurrency %d, got %d", DefaultBackfillConcurrency, cfg.BackfillConcurrency)
	}

	if cfg.HookRate != DefaultHookRate {
		t.Errorf("expected default hook rate %v, got %v", DefaultHookRate, cfg.HookRate)
	}
}

func TestValidate_HookRateMustBePositive(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.HookRate = -1

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected an error for a non-positive rate, got nil")
	}

	if !strings.Contains(err.Error(), "hook-rate must be greater than 0") {
		t.Errorf("expected error to mention the rate, got: %v", err)
	}
}

func TestValidate_BackfillMode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mode    string
		wantErr bool
	}{
		{"auto", string(BackfillModeAuto), false},
		{"off", string(BackfillModeOff), false},
		{"force", string(BackfillModeForce), false},
		{"unknown", "sometimes", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := validConfig()
			cfg.BackfillMode = tc.mode

			err := cfg.Validate()
			if tc.wantErr && err == nil {
				t.Fatal("expected an error, got nil")
			}

			if !tc.wantErr && err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}

			if tc.wantErr && !strings.Contains(err.Error(), "backfill must be one of") {
				t.Errorf("expected error to name the accepted modes, got: %v", err)
			}
		})
	}
}

func TestValidate_BackfillRateMustBePositive(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.BackfillRate = -1

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected an error for a non-positive rate, got nil")
	}

	if !strings.Contains(err.Error(), "backfill-rate must be greater than 0") {
		t.Errorf("expected error to mention the rate, got: %v", err)
	}
}

func TestValidate_BackfillConcurrencyMustBePositive(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.BackfillConcurrency = -2

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected an error for a concurrency below 1, got nil")
	}

	if !strings.Contains(err.Error(), "backfill-concurrency must be at least 1") {
		t.Errorf("expected error to mention the concurrency, got: %v", err)
	}
}

func TestParseBackfillSince(t *testing.T) {
	t.Parallel()

	tests := []struct {
		check   func(*testing.T, time.Time)
		name    string
		since   string
		wantErr bool
	}{
		{
			name:  "empty walks the full history",
			since: "",
			check: func(t *testing.T, got time.Time) {
				t.Helper()

				if !got.IsZero() {
					t.Errorf("expected the zero time, got %s", got)
				}
			},
		},
		{
			name:  "calendar date",
			since: "2024-01-15",
			check: func(t *testing.T, got time.Time) {
				t.Helper()

				want := time.Date(2024, time.January, 15, 0, 0, 0, 0, time.UTC)
				if !got.Equal(want) {
					t.Errorf("expected %s, got %s", want, got)
				}
			},
		},
		{
			name:  "duration counted back from now",
			since: "24h",
			check: func(t *testing.T, got time.Time) {
				t.Helper()

				elapsed := time.Since(got)
				if elapsed < 23*time.Hour || elapsed > 25*time.Hour {
					t.Errorf("expected roughly 24h ago, got %s", got)
				}
			},
		},
		{name: "garbage", since: "last tuesday", wantErr: true},
		{name: "negative duration", since: "-24h", wantErr: true},
		{name: "zero duration", since: "0s", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := validConfig()
			cfg.BackfillSince = tc.since

			got, err := cfg.ParseBackfillSince()

			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}

				return
			}

			if err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}

			tc.check(t, got)
		})
	}
}

func TestValidate_ReportsAnUnreadableBackfillWindow(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.BackfillSince = "last tuesday"

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected an error, got nil")
	}

	if !strings.Contains(err.Error(), "backfill-since must be a date") {
		t.Errorf("expected error to explain the accepted formats, got: %v", err)
	}
}

func TestValidate_RejectsAnUnknownHookScope(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.HookScope = "everything"

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected an unknown hook scope to be rejected")
	}

	if !strings.Contains(err.Error(), "hook-scope") {
		t.Errorf("expected the error to name the flag, got: %v", err)
	}
}

func TestValidate_AcceptsEveryHookScope(t *testing.T) {
	t.Parallel()

	for _, scope := range []HookScope{HookScopeAuto, HookScopeGroup, HookScopeProject} {
		cfg := validConfig()
		cfg.HookScope = string(scope)

		if err := cfg.Validate(); err != nil {
			t.Errorf("scope %q: expected no error, got: %v", scope, err)
		}
	}
}

func TestValidate_DefaultsHookScopeToAuto(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.HookScope = ""

	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if cfg.HookScope != string(HookScopeAuto) {
		t.Errorf("expected the scope to default to resolving from the license, got %q", cfg.HookScope)
	}
}
