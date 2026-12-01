//go:build e2e

package e2e

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestCatalogEndToEnd produces one of every activity the catalog tracks on
// a real GitLab and checks each criteria advanced, three times over: as
// the webhooks report it live, as a historical backfill reads it back, and
// as a reconciliation pass reads it back. A fourth pass backfills over the
// live database, which must change nothing.
//
// It needs:
//
//	E2E_GITLAB_URL    the instance, as this test reaches it
//	E2E_GITLAB_TOKEN  an admin token with the api and sudo scopes
//	E2E_APP_BIN       the built gitlab-achievements binary
//	E2E_WEBHOOK_URL   the app's base URL as GitLab reaches it
//	                  (e.g. http://e2e-host.internal:18080)
//
// and optionally E2E_APP_PORT (18080) and E2E_ARTIFACTS, a directory the
// app's logs, its databases and a report are written to.
//
// The instance is left with the users, groups and achievements the run
// created. Point it at one you can throw away.
func TestCatalogEndToEnd(t *testing.T) {
	t.Parallel()

	gitlabURL := os.Getenv("E2E_GITLAB_URL")
	token := os.Getenv("E2E_GITLAB_TOKEN")
	bin := os.Getenv("E2E_APP_BIN")
	webhookURL := os.Getenv("E2E_WEBHOOK_URL")

	if gitlabURL == "" || token == "" || bin == "" || webhookURL == "" {
		t.Skip("set E2E_GITLAB_URL, E2E_GITLAB_TOKEN, E2E_APP_BIN and E2E_WEBHOOK_URL; see test/e2e/run.sh")
	}

	artifacts := os.Getenv("E2E_ARTIFACTS")
	if artifacts == "" {
		artifacts = t.TempDir()
	}

	must(t, os.MkdirAll(artifacts, 0o750))

	port := os.Getenv("E2E_APP_PORT")
	if port == "" {
		port = "18080"
	}

	// Generous retries: a GitLab squeezed onto a CI runner restarts Puma
	// now and then, and a minute of 502s should not fail the run.
	gl, err := gitlab.NewClient(token, gitlab.WithBaseURL(gitlabURL),
		gitlab.WithCustomRetryMax(30), gitlab.WithCustomRetryWaitMinMax(2*time.Second, 10*time.Second))
	must(t, err)

	version, _, err := gl.Version.GetVersion()
	must(t, err)

	t.Logf("GitLab %s (%s)", version.Version, version.Revision)

	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	namespace := "achievements-" + stamp

	_, _, err = gl.Groups.CreateGroup(&gitlab.CreateGroupOptions{Name: new(namespace), Path: new(namespace)})
	must(t, err)

	fx := newFixture(t, gl, gitlabURL, token, stamp)

	app := appConfig{
		bin:        bin,
		gitlabURL:  gitlabURL,
		readToken:  readToken(t, gl),
		writeToken: token,
		namespace:  namespace,
		secret:     randomHex(t),
		webhookURL: webhookURL,
		listenPort: port,
		logDir:     artifacts,
	}

	rep := &report{gitlab: version.Version}

	t.Cleanup(func() { rep.write(t, artifacts) })

	// Phase 1: live. The server has to be up, and its hook registered on
	// the project, before anything happens.
	liveDB := freshDB(t, artifacts, "webhook")
	live := app.startServer(t, "webhook", liveDB, "BACKFILL=off", "RECONCILE=off")
	waitForHook(t, gl, fx.project.ID, webhookURL)

	expectations := fx.run(t)

	got := waitForCounters(live, expectations, fx, 3*time.Minute)
	rep.add("webhook", expectations, got, fx, false)

	live.stop()

	// Overlap: a backfill over what the webhooks already counted must
	// change nothing. The expectations are exact, so a dedup key one path
	// spells differently from the other shows up here as a doubled count.
	app.runOnce(t, "overlap", liveDB, "backfill", "BACKFILL=force")

	overlap := app.startServer(t, "overlap-read", liveDB, "BACKFILL=off", "RECONCILE=off")
	rep.add("webhook+backfill", expectations, waitForCounters(overlap, expectations, fx, 10*time.Second), fx, false)
	overlap.stop()

	// Phases 2 and 3: lookback. Each one-shot subcommand fills a database
	// of its own, which a server is then started on just to read it back.
	for _, phase := range []struct {
		name, subcommand string
		// primeEmpty runs a backfill floored in the future first, as reconcile
		// only runs after a completed backfill.
		primeEmpty bool
	}{
		{name: "backfill", subcommand: "backfill"},
		{name: "reconcile", subcommand: "reconcile", primeEmpty: true},
	} {
		dbPath := freshDB(t, artifacts, phase.name)

		if phase.primeEmpty {
			app.runOnce(t, phase.name+"-prime", dbPath, "backfill", "BACKFILL_SINCE=2099-01-01")
		}

		app.runOnce(t, phase.name, dbPath, phase.subcommand, "BACKFILL=force", "RECONCILE_LOOKBACK=48h")

		reader := app.startServer(t, phase.name+"-read", dbPath, "BACKFILL=off", "RECONCILE=off")
		read := waitForCounters(reader, expectations, fx, 10*time.Second)
		rep.add(phase.name, expectations, read, fx, true)
		reader.stop()
	}

	for _, failure := range rep.failures {
		t.Error(failure)
	}
}

// waitForCounters polls until every expectation is met or timeout passes,
// and returns the counters as last read.
func waitForCounters(srv *server, expectations []expectation, fx *fixture, timeout time.Duration) map[string]map[string]int64 {
	deadline := time.Now().Add(timeout)

	for {
		got := map[string]map[string]int64{}

		for _, user := range []*gitlab.User{fx.alice, fx.bob} {
			counters, err := srv.counters(user.Username)
			if err != nil {
				counters = map[string]int64{}
			}

			got[user.Username] = counters
		}

		if allMet(expectations, got) || time.Now().After(deadline) {
			return got
		}

		time.Sleep(3 * time.Second)
	}
}

func allMet(expectations []expectation, got map[string]map[string]int64) bool {
	for _, e := range expectations {
		if !met(e, got[e.user][e.criteria]) {
			return false
		}
	}

	return true
}

func met(e expectation, got int64) bool {
	if e.exact {
		return got == e.want
	}

	return got >= e.want
}

// waitForHook waits for the server's background webhook sweep to have
// registered the app's hook on the project. Readiness does not wait for
// that sweep, so a Ready server may not have reached the project yet.
func waitForHook(t *testing.T, gl *gitlab.Client, projectID int64, webhookURL string) {
	t.Helper()

	for range 60 {
		hooks, _, err := gl.Projects.ListProjectHooks(projectID, nil)
		must(t, err)

		for _, hook := range hooks {
			if strings.HasPrefix(hook.URL, strings.TrimSuffix(webhookURL, "/")) {
				return
			}
		}

		time.Sleep(2 * time.Second)
	}

	t.Fatalf("no hook pointing at %s was registered on project %d", webhookURL, projectID)
}

// freshDB names an empty database file for one phase, removing whatever an
// earlier run left at the same path: E2E_ARTIFACTS is kept between runs, and
// a database from one would point at another run's achievements.
func freshDB(t *testing.T, dir, name string) string {
	t.Helper()

	path := filepath.Join(dir, name+".db")

	for _, suffix := range []string{"", "-wal", "-shm"} {
		err := os.Remove(path + suffix)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}

	return path
}

// readToken mints a read_api token for the admin the suite runs as. The app
// refuses to be given one credential for both roles.
func readToken(t *testing.T, gl *gitlab.Client) string {
	t.Helper()

	admin, _, err := gl.Users.CurrentUser()
	must(t, err)

	expires := gitlab.ISOTime(time.Now().AddDate(0, 0, 7))

	pat, _, err := gl.Users.CreatePersonalAccessToken(admin.ID, &gitlab.CreatePersonalAccessTokenOptions{
		Name: new("e2e-read"), Scopes: &[]string{"read_api"}, ExpiresAt: &expires,
	})
	must(t, err)

	return pat.Token
}

func randomHex(t *testing.T) string {
	t.Helper()

	b := make([]byte, 24)
	_, err := rand.Read(b)
	must(t, err)

	return hex.EncodeToString(b)
}
