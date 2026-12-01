package cmd

import (
	"io"
	"net"
	"net/http"
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
)

func TestStartMetricsServer_FailsOnAnAddressInUse(t *testing.T) {
	t.Parallel()

	taken, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to reserve a port: %v", err)
	}

	closeOnCleanup(t, taken)

	_, err = startMetricsServer(&config.Config{MetricsAddr: taken.Addr().String()})
	if err == nil {
		t.Fatal("expected binding an address already in use to fail the start")
	}
}

func TestStartMetricsServer_ServesMetrics(t *testing.T) {
	t.Parallel()

	probe, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to find a free port: %v", err)
	}

	addr := probe.Addr().String()

	if err = probe.Close(); err != nil {
		t.Fatalf("failed to release the port: %v", err)
	}

	stop, err := startMetricsServer(&config.Config{MetricsAddr: addr})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	t.Cleanup(stop)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/metrics", http.NoBody)
	if err != nil {
		t.Fatalf("failed to build request: %v", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("failed to scrape metrics: %v", err)
	}

	t.Cleanup(func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /metrics, got %d", resp.StatusCode)
	}
}

func TestStartMetricsServer_Disabled(t *testing.T) {
	t.Parallel()

	stop, err := startMetricsServer(&config.Config{MetricsAddr: config.MetricsDisabled})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	stop()
}

// closeOnCleanup closes closer when the test ends, reporting a failure.
func closeOnCleanup(t *testing.T, closer io.Closer) {
	t.Helper()

	t.Cleanup(func() {
		if err := closer.Close(); err != nil {
			t.Error(err)
		}
	})
}
