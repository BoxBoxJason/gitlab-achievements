//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
)

// report is the matrix of criteria against path the suite produces, as a
// Markdown table, written for a CI job summary as much as for the log.
type report struct {
	gitlab   string
	phases   []string
	rows     map[string]map[string]string // criteria/user -> phase -> cell
	failures []string
}

func (r *report) add(phase string, expectations []expectation, got map[string]map[string]int64, fx *fixture, lookback bool) {
	r.phases = append(r.phases, phase)

	if r.rows == nil {
		r.rows = map[string]map[string]string{}
	}

	cell := func(key string) map[string]string {
		if r.rows[key] == nil {
			r.rows[key] = map[string]string{}
		}

		return r.rows[key]
	}

	expected := map[string]bool{}

	for _, e := range expectations {
		key := e.criteria + " / " + shortName(e.user)
		expected[key] = true
		actual := got[e.user][e.criteria]

		switch {
		case lookback && e.webhookOnly:
			cell(key)[phase] = fmt.Sprintf("n/a (%d)", actual)
		case met(e, actual):
			cell(key)[phase] = fmt.Sprintf("✅ %d", actual)
		default:
			op := "="
			if !e.exact {
				op = "≥"
			}

			cell(key)[phase] = fmt.Sprintf("❌ %d (want %s%d)", actual, op, e.want)
			r.failures = append(r.failures, fmt.Sprintf("%s: %s for %s is %d, want %s%d (%s)",
				phase, e.criteria, e.user, actual, op, e.want, e.what))
		}
	}

	// Criteria the scenario does not drive are reported as read, so a
	// regression that starts crediting them by mistake is visible too.
	for _, c := range catalog.AllCriteria() {
		for _, user := range []*gitlab.User{fx.alice, fx.bob} {
			key := c.Key + " / " + shortName(user.Username)
			if expected[key] {
				continue
			}

			if actual := got[user.Username][c.Key]; actual != 0 {
				cell(key)[phase] = fmt.Sprintf("· %d", actual)
			}
		}
	}
}

func shortName(username string) string {
	name, _, _ := strings.Cut(username, "-")

	return name
}

func (r *report) write(t *testing.T, dir string) {
	t.Helper()

	var b strings.Builder

	fmt.Fprintf(&b, "## Catalog end-to-end on GitLab %s\n\n", r.gitlab)
	fmt.Fprintf(&b, "| criteria / user | %s |\n|---|%s\n", strings.Join(r.phases, " | "), strings.Repeat("---|", len(r.phases)))

	keys := make([]string, 0, len(r.rows))
	for key := range r.rows {
		keys = append(keys, key)
	}

	slices.Sort(keys)

	for _, key := range keys {
		cells := make([]string, 0, len(r.phases))
		for _, phase := range r.phases {
			cells = append(cells, r.rows[key][phase])
		}

		fmt.Fprintf(&b, "| %s | %s |\n", key, strings.Join(cells, " | "))
	}

	fmt.Fprintf(&b, "\n%d failure(s). `n/a` marks criteria the Events API cannot report; `·` a counter the scenario does not drive.\n", len(r.failures))

	t.Log("\n" + b.String())

	if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte(b.String()), 0o600); err != nil {
		t.Logf("failed to write the report: %v", err)
	}

	if summary := os.Getenv("GITHUB_STEP_SUMMARY"); summary != "" {
		appendSummary(t, summary, b.String())
	}
}

// appendSummary appends report to the GitHub step summary file.
func appendSummary(t *testing.T, path, report string) {
	t.Helper()

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Logf("failed to open the step summary: %v", err)

		return
	}

	if _, err = f.WriteString(report); err != nil {
		t.Logf("failed to write the step summary: %v", err)
	}

	if err = f.Close(); err != nil {
		t.Logf("failed to close the step summary: %v", err)
	}
}
