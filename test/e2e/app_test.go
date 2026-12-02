//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// appConfig is what one run of the binary is pointed at. Every phase gets
// its own database, so a phase's counters are only ever what its own path
// produced.
type appConfig struct {
	bin        string
	gitlabURL  string
	readToken  string
	writeToken string
	namespace  string
	secret     string
	webhookURL string
	listenPort string
	logDir     string
}

// env is the configuration a run of the binary gets, on top of the
// per-phase settings the caller adds.
func (c *appConfig) env(dbPath string, extra ...string) []string {
	return append([]string{
		"PATH=" + os.Getenv("PATH"),
		"GITLAB_URL=" + c.gitlabURL,
		"GITLAB_READ_TOKEN=" + c.readToken,
		"GITLAB_WRITE_TOKEN=" + c.writeToken,
		"ACHIEVEMENTS_NAMESPACE=" + c.namespace,
		"WEBHOOK_SECRET=" + c.secret,
		"PUBLIC_URL=http://127.0.0.1:" + c.listenPort,
		"WEBHOOK_URL=" + c.webhookURL,
		"DATABASE_DSN=sqlite://" + dbPath,
		"LISTEN_ADDR=:" + c.listenPort,
		"METRICS_ADDR=off",
		"LOG_LEVEL=debug",
		// Project hooks work on every tier and license, so the suite does
		// not depend on what the instance under test is licensed for.
		"HOOK_SCOPE=project",
		"HOOK_RATE=50",
		"BACKFILL_RATE=50",
	}, extra...)
}

// command builds a run of the binary whose output lands in logDir under
// name, so a failed CI run can be read after the fact.
func (c *appConfig) command(ctx context.Context, t *testing.T, name string, env []string, args ...string) *exec.Cmd {
	t.Helper()

	logFile, err := os.Create(filepath.Join(c.logDir, name+".log"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if closeErr := logFile.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})

	cmd := exec.CommandContext(ctx, c.bin, args...)
	cmd.Env = env
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 30 * time.Second

	return cmd
}

// server is a serving run of the binary.
type server struct {
	t       *testing.T
	cmd     *exec.Cmd
	done    chan error
	baseURL string
}

// startServer runs the binary in serving mode and waits until it reports
// ready, which is after bootstrap has reconciled the catalog. The hooks are
// registered by a background sweep after that, so a test that needs one
// waits for it with waitForHook.
func (c *appConfig) startServer(t *testing.T, name, dbPath string, extra ...string) *server {
	t.Helper()

	cmd := c.command(context.Background(), t, name, c.env(dbPath, extra...))

	err := cmd.Start()
	if err != nil {
		t.Fatal(err)
	}

	srv := &server{t: t, cmd: cmd, baseURL: "http://127.0.0.1:" + c.listenPort, done: make(chan error, 1)}

	go func() { srv.done <- cmd.Wait() }()

	t.Cleanup(srv.stop)

	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case exitErr := <-srv.done:
			t.Fatalf("%s exited before becoming ready: %v (see %s.log)", name, exitErr, name)
		default:
		}

		if srv.ready() {
			return srv
		}

		time.Sleep(time.Second)
	}

	t.Fatalf("%s did not become ready within 5 minutes (see %s.log)", name, name)

	return nil
}

// ready reports whether the server answers /readyz with 200.
func (s *server) ready() bool {
	req, err := http.NewRequestWithContext(s.t.Context(), http.MethodGet, s.baseURL+"/readyz", http.NoBody)
	if err != nil {
		s.t.Fatal(err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}

	if closeErr := resp.Body.Close(); closeErr != nil {
		s.t.Log(closeErr)
	}

	return resp.StatusCode == http.StatusOK
}

// stop shuts the server down gracefully, so its queue drains and the next
// phase can take the port.
func (s *server) stop() {
	if s.cmd.ProcessState != nil {
		return
	}

	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		s.t.Logf("failed to signal the server: %v", err)
	}

	select {
	case err := <-s.done:
		s.logExit(err)
	case <-time.After(45 * time.Second):
		if err := s.cmd.Process.Kill(); err != nil {
			s.t.Logf("failed to kill the server: %v", err)
		}

		s.logExit(<-s.done)
	}
}

// logExit logs how the server exited, when it was not cleanly.
func (s *server) logExit(err error) {
	if err != nil {
		s.t.Logf("server exited: %v", err)
	}
}

// runOnce runs one of the binary's one-shot subcommands (backfill,
// reconcile) to completion.
func (c *appConfig) runOnce(t *testing.T, name, dbPath, subcommand string, extra ...string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	err := c.command(ctx, t, name, c.env(dbPath, extra...), subcommand).Run()
	if err != nil {
		t.Fatalf("%s failed: %v (see %s.log)", name, err, name)
	}
}

// counters reads a user's per-criteria totals back through the app's API.
// A user the app has never seen is reported as having nothing.
func (s *server) counters(username string) (map[string]int64, error) {
	req, err := http.NewRequestWithContext(s.t.Context(), http.MethodGet, s.baseURL+"/api/v1/users/"+username, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("build request for user %s: %w", username, err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET user %s: %w", username, err)
	}

	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			s.t.Log(closeErr)
		}
	}()

	if resp.StatusCode == http.StatusNotFound {
		return map[string]int64{}, nil
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET user %s: %s", username, resp.Status)
	}

	var detail userDetail

	err = json.NewDecoder(resp.Body).Decode(&detail)
	if err != nil {
		return nil, fmt.Errorf("decode user %s: %w", username, err)
	}

	out := make(map[string]int64, len(detail.Counters))
	for _, c := range detail.Counters {
		out[c.CriteriaKey] = c.Count
	}

	return out, nil
}

// userDetail is the part of the API's user record the suite reads.
type userDetail struct {
	Counters []userCounter `json:"counters"`
}

// userCounter is one criteria total in a user record.
type userCounter struct {
	CriteriaKey string `json:"criteria_key"`
	Count       int64  `json:"count"`
}
