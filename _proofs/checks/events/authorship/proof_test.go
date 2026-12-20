//proof:target internal/eventsapi

package eventsapi

import (
	"context"
	"math/rand/v2"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// authorshipEmails is an EmailSource with one fixed answer.
type authorshipEmails []string

func (e authorshipEmails) UserEmails(context.Context, int64) ([]string, error) {
	return e, nil
}

// authorshipCommits is a CommitSource returning fixed author emails, at most limit of them.
type authorshipCommits []string

func (c authorshipCommits) NewestCommits(_ any, _ string, limit int64, _ ...gitlab.RequestOptionFunc) ([]*gitlab.Commit, error) {
	commits := make([]*gitlab.Commit, 0, len(c))
	for _, email := range c[:min(int64(len(c)), limit)] {
		commits = append(commits, &gitlab.Commit{AuthorEmail: email})
	}

	return commits, nil
}

// TestProofAuthorship checks AUTH-1 to AUTH-3: over random pushes, Authored
// is the number of inspected authors whose normalized email the pusher owns,
// at most the push's total, the empty address owned by nobody.
func TestProofAuthorship(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(23, 24))
	addresses := []string{"", " ", "a@x.org", "A@X.org", " a@x.org ", "b@x.org", "c@y.org", "C@Y.ORG"}

	for run := range 3000 {
		owned := make(authorshipEmails, random.IntN(4))
		for i := range owned {
			owned[i] = addresses[random.IntN(len(addresses))]
		}

		authors := make([]string, random.IntN(150))
		for i := range authors {
			authors[i] = addresses[random.IntN(len(addresses))]
		}

		push := &Push{Before: "aaaaaaa", After: "bbbbbbb", ProjectID: 1, PusherID: 10, Total: random.Int64N(160)}
		if random.IntN(2) == 0 {
			push.AuthorEmails = authors
		}

		got, err := NewCounter(owned, authorshipCommits(authors)).Authored(t.Context(), push)
		if err != nil {
			t.Fatal(err)
		}

		inspected := authors
		if int64(len(authors)) < push.Total || push.AuthorEmails == nil {
			inspected = authors[:min(int64(len(authors)), push.Total, maxInspectedCommits)]
		}

		set := map[string]bool{}
		for _, email := range owned {
			if normalized := normalizeEmail(email); normalized != "" {
				set[normalized] = true
			}
		}

		var want int64

		for _, email := range inspected {
			if set[normalizeEmail(email)] {
				want++
			}
		}

		want = min(want, push.Total)

		if got != want || got > push.Total || got > int64(len(inspected)) {
			t.Fatalf("run %d: owned %q, %d commits, push %+v: credited %d, want %d", run, owned, len(authors), push, got, want)
		}

		if len(set) == 0 && got != 0 {
			t.Fatalf("run %d: a pusher without emails was credited %d", run, got)
		}
	}
}
