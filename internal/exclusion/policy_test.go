package exclusion_test

import (
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/exclusion"
)

func mustPolicy(t *testing.T, excludeBots bool, users []string, pattern string) exclusion.Policy {
	t.Helper()

	policy, err := exclusion.NewPolicy(excludeBots, users, pattern)
	if err != nil {
		t.Fatalf("failed to build policy: %v", err)
	}

	return policy
}

func TestPolicy_Decide(t *testing.T) {
	t.Parallel()

	policy := mustPolicy(t, true, []string{"Renovate", "@dependabot", "4242"}, `^svc-`)

	tests := []struct {
		name    string
		want    exclusion.Reason
		subject exclusion.Subject
	}{
		{"a person takes part", exclusion.Included, exclusion.Subject{ID: 1, Username: "alice"}},
		{"flagged bot", exclusion.Bot, exclusion.Subject{ID: 2, Username: "deploy", IsBot: true}},
		{"project access token user", exclusion.Bot, exclusion.Subject{ID: 3, Username: "project_12_bot_3f9a0c2e"}},
		{"group access token user", exclusion.Bot, exclusion.Subject{ID: 4, Username: "group_7_bot"}},
		{"ghost user", exclusion.Bot, exclusion.Subject{ID: 5, Username: "ghost"}},
		{"bot-like but human username", exclusion.Included, exclusion.Subject{ID: 6, Username: "abbot"}},
		{"configured username, case-insensitive", exclusion.Configured, exclusion.Subject{ID: 7, Username: "renovate"}},
		{"configured username with @", exclusion.Configured, exclusion.Subject{ID: 8, Username: "dependabot"}},
		{"configured ID", exclusion.Configured, exclusion.Subject{ID: 4242, Username: "carol"}},
		{"configured pattern", exclusion.Configured, exclusion.Subject{ID: 9, Username: "svc-ci"}},
		{"opt-out wins over everything", exclusion.OptedOut, exclusion.Subject{ID: 10, Username: "renovate", IsBot: true, OptedOut: true}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			if got := policy.Decide(test.subject); got != test.want {
				t.Errorf("Decide(%+v) = %q, want %q", test.subject, got, test.want)
			}
		})
	}
}

func TestPolicy_BotsCanBeIncluded(t *testing.T) {
	t.Parallel()

	policy := mustPolicy(t, false, nil, "")

	if got := policy.Decide(exclusion.Subject{ID: 1, Username: "project_1_bot", IsBot: true}); got != exclusion.Included {
		t.Fatalf("expected bots to take part when bot exclusion is off, got %q", got)
	}
}

func TestNewPolicy_RejectsAnInvalidPattern(t *testing.T) {
	t.Parallel()

	_, err := exclusion.NewPolicy(true, nil, "(unclosed")
	if err == nil {
		t.Fatal("expected an invalid pattern to be rejected")
	}
}
