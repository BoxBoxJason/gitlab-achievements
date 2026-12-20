//proof:target internal/webhook

package webhook

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestProofMilestones checks HOOK-MILE-1 and HOOK-MILE-2: over random
// listings, newest first, latestEventOf returns an event of the target that
// no other event of it is more recent than, and nil only when the listing
// has none.
func TestProofMilestones(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(27, 28))
	base := time.Date(2024, time.May, 3, 10, 0, 0, 0, time.UTC)

	for run := range 20000 {
		events := make([]*gitlab.ProjectEvent, random.IntN(8))
		createdAt := map[*gitlab.ProjectEvent]time.Time{}

		for i := range events {
			at := base.Add(time.Duration(random.IntN(6)) * time.Minute)
			events[i] = &gitlab.ProjectEvent{ID: int64(i), TargetID: random.Int64N(4), AuthorID: random.Int64N(3), CreatedAt: at.Format(time.RFC3339)}
			createdAt[events[i]] = at
		}

		slices.SortStableFunc(events, func(a, b *gitlab.ProjectEvent) int { return createdAt[b].Compare(createdAt[a]) })

		target := random.Int64N(4)

		latest, err := latestEventOf(func(yield func(*gitlab.ProjectEvent, error) bool) {
			for _, event := range events {
				if !yield(event, nil) {
					return
				}
			}
		}, target)
		if err != nil {
			t.Fatal(err)
		}

		present := slices.ContainsFunc(events, func(e *gitlab.ProjectEvent) bool { return e.TargetID == target })
		if (latest != nil) != present {
			t.Fatalf("run %d: returned %v, the listing has an event of %d: %v", run, latest, target, present)
		}

		if latest == nil {
			continue
		}

		if latest.TargetID != target || !slices.Contains(events, latest) {
			t.Fatalf("run %d: returned event %d of target %d, want one of %d", run, latest.ID, latest.TargetID, target)
		}

		for _, event := range events {
			if event.TargetID == target && createdAt[event].After(createdAt[latest]) {
				t.Fatalf("run %d: event %d of %d is more recent than the returned %d", run, event.ID, target, latest.ID)
			}
		}
	}
}
