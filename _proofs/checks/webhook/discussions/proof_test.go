//proof:target internal/webhook

package webhook

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestProofDiscussions checks HOOK-DISC-1: over random discussions,
// lastResolvedNote returns a note exactly when every resolvable note is
// resolved by someone and there is one, and returns one resolved last.
func TestProofDiscussions(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(25, 26))
	base := time.Date(2024, time.May, 3, 10, 0, 0, 0, time.UTC)

	for run := range 20000 {
		notes := make([]*gitlab.Note, random.IntN(6))

		for i := range notes {
			if random.IntN(10) == 0 {
				continue
			}

			resolvedAt := base.Add(time.Duration(random.IntN(5)) * time.Minute)
			note := &gitlab.Note{
				ID:         int64(i),
				Resolvable: random.IntN(4) > 0,
				Resolved:   random.IntN(5) > 0,
				ResolvedAt: &resolvedAt,
			}

			if random.IntN(6) > 0 {
				note.ResolvedBy.ID = 1 + random.Int64N(3)
			}

			notes[i] = note
		}

		var resolvable []*gitlab.Note

		settled := true

		for _, note := range notes {
			if note != nil && note.Resolvable {
				resolvable = append(resolvable, note)
				settled = settled && note.Resolved && note.ResolvedBy.ID != 0
			}
		}

		last := lastResolvedNote(notes)

		if (last != nil) != (settled && len(resolvable) > 0) {
			t.Fatalf("run %d: returned %v for %d resolvable notes, all resolved %v", run, last, len(resolvable), settled)
		}

		if last == nil {
			continue
		}

		if !slices.Contains(resolvable, last) {
			t.Fatalf("run %d: returned a note that is not a resolvable one of the discussion", run)
		}

		for _, note := range resolvable {
			if note.ResolvedAt.After(*last.ResolvedAt) {
				t.Fatalf("run %d: note %d was resolved after the returned note %d", run, note.ID, last.ID)
			}
		}
	}
}
