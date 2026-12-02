package config

import (
	"strings"
	"testing"
	"time"
)

func TestValidate_AppliesReconcileDefaults(t *testing.T) {
	t.Parallel()

	cfg := validConfig()

	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if cfg.ReconcileMode != string(DefaultReconcileMode) {
		t.Errorf("expected default reconcile mode %q, got %q", DefaultReconcileMode, cfg.ReconcileMode)
	}

	if cfg.ReconcileInterval != DefaultReconcileInterval {
		t.Errorf("expected default reconcile interval %v, got %v", DefaultReconcileInterval, cfg.ReconcileInterval)
	}

	if cfg.ReconcileLookback != DefaultReconcileLookback {
		t.Errorf("expected default reconcile lookback %v, got %v", DefaultReconcileLookback, cfg.ReconcileLookback)
	}
}

func TestValidate_DefaultReconcileWindowsOverlap(t *testing.T) {
	t.Parallel()

	if DefaultReconcileLookback <= DefaultReconcileInterval {
		t.Errorf("expected the default look-back (%v) to exceed the default interval (%v)",
			DefaultReconcileLookback, DefaultReconcileInterval)
	}
}

func TestValidate_ReconcileMode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mode    string
		wantErr bool
	}{
		{name: "auto", mode: string(ReconcileModeAuto)},
		{name: "off", mode: string(ReconcileModeOff)},
		{name: "unknown", mode: "sometimes", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := validConfig()
			cfg.ReconcileMode = tc.mode

			err := cfg.Validate()
			if tc.wantErr && err == nil {
				t.Fatal("expected an error, got nil")
			}

			if !tc.wantErr && err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}

			if tc.wantErr && !strings.Contains(err.Error(), "reconcile must be one of") {
				t.Errorf("expected the error to name the mode, got: %v", err)
			}
		})
	}
}

func TestValidate_RejectsAReconcileWindowThatDoesNotOverlap(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.ReconcileInterval = 24 * time.Hour
	cfg.ReconcileLookback = 24 * time.Hour

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected an error for a non-overlapping window, got nil")
	}

	if !strings.Contains(err.Error(), "must be greater than reconcile-interval") {
		t.Errorf("expected the error to explain the overlap, got: %v", err)
	}
}

func TestValidate_ReconcileDurationsMustBePositive(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		want     string
		interval time.Duration
		lookback time.Duration
	}{
		{
			name:     "negative interval",
			interval: -time.Hour,
			lookback: DefaultReconcileLookback,
			want:     "reconcile-interval must be greater than 0",
		},
		{
			name:     "negative lookback",
			interval: DefaultReconcileInterval,
			lookback: -time.Hour,
			want:     "reconcile-lookback must be greater than 0",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := validConfig()
			cfg.ReconcileInterval = tc.interval
			cfg.ReconcileLookback = tc.lookback

			err := cfg.Validate()
			if err == nil {
				t.Fatal("expected an error, got nil")
			}

			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("expected the error to mention %q, got: %v", tc.want, err)
			}
		})
	}
}

func TestValidate_DefaultsMetricsAddr(t *testing.T) {
	t.Parallel()

	cfg := validConfig()

	err := cfg.Validate()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.MetricsAddr != DefaultMetricsAddr || !cfg.MetricsEnabled() {
		t.Fatalf("expected metrics on %q by default, got %q (enabled=%v)", DefaultMetricsAddr, cfg.MetricsAddr, cfg.MetricsEnabled())
	}
}

func TestValidate_MetricsCanBeDisabled(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.MetricsAddr = MetricsDisabled

	err := cfg.Validate()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.MetricsEnabled() {
		t.Fatal("expected metrics to be disabled")
	}
}

func TestValidate_MetricsAddrMustDifferFromListenAddr(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.ListenAddr = ":8080"
	cfg.MetricsAddr = ":8080"

	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "must not share a port") {
		t.Fatalf("expected a collision error, got %v", err)
	}
}

func TestValidate_MetricsAddrMustNotShareTheListenPort(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		listen, metrics string
		collide         bool
	}{
		{":8080", "0.0.0.0:8080", true},
		{"[::]:8080", "127.0.0.1:8080", true},
		{"127.0.0.1:8080", "127.0.0.1:8080", true},
		{"127.0.0.1:8080", "10.0.0.1:8080", false},
		{":8080", ":9464", false},
	} {
		cfg := validConfig()
		cfg.ListenAddr = tc.listen
		cfg.MetricsAddr = tc.metrics

		err := cfg.Validate()
		if got := err != nil && strings.Contains(err.Error(), "must not share a port"); got != tc.collide {
			t.Errorf("listen %q, metrics %q: collision reported %v, want %v (err: %v)", tc.listen, tc.metrics, got, tc.collide, err)
		}
	}
}

func TestValidate_RejectsAnInvalidExcludePattern(t *testing.T) {
	t.Parallel()

	cfg := validConfig()
	cfg.ExcludeUsernamePattern = "(unclosed"

	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "exclude-username-pattern") {
		t.Fatalf("expected the pattern to be rejected, got %v", err)
	}
}
