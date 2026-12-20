//proof:target internal/webhook

package webhook

import (
	"math/rand/v2"
	"testing"
	"time"
)

// timestampsLayouts are the layouts GitLab writes timestamps in, and one it does not.
var timestampsLayouts = []string{time.RFC3339, "2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700", time.RFC1123}

// timestampsRandom returns a timestamp within two hours of around, as a
// random layout and offset writes it, or garbage.
func timestampsRandom(random *rand.Rand, around time.Time) string {
	switch random.IntN(10) {
	case 0:
		return ""
	case 1:
		return "yesterday"
	}

	instant := around.Add(time.Duration(random.Int64N(int64(4*time.Hour))) - 2*time.Hour).Truncate(time.Second)
	zone := time.FixedZone("", (random.IntN(27*4)-12*4)*15*60)

	if random.IntN(4) == 0 {
		zone = time.UTC
	}

	return instant.In(zone).Format(timestampsLayouts[random.IntN(len(timestampsLayouts))])
}

// TestProofTimestamps checks HOOK-TIME-1 and HOOK-TIME-2 over random
// timestamps in every layout and offset: an action is dated within an hour of
// its delivery, and a merge counts as fast exactly when both times are known
// and it was merged within an hour after it was opened.
func TestProofTimestamps(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(49, 50))
	base := time.Date(2024, time.May, 3, 10, 0, 0, 0, time.UTC)

	for range 200_000 {
		receivedAt := base.Add(time.Duration(random.Int64N(int64(48 * time.Hour))))
		raw := timestampsRandom(random, receivedAt)

		dated := parseActionTime(raw, receivedAt)
		if dated.Before(receivedAt.Add(-time.Hour)) || dated.After(receivedAt.Add(time.Hour)) {
			t.Fatalf("%q delivered at %s is dated %s", raw, receivedAt, dated)
		}

		if parsed, ok := parseTimestamp(raw); ok && parsed.Sub(receivedAt).Abs() <= time.Hour && !dated.Equal(parsed) {
			t.Fatalf("%q delivered at %s is dated %s, not its own time", raw, receivedAt, dated)
		}

		createdAt, mergedAt := raw, timestampsRandom(random, receivedAt)
		created, createdKnown := parseTimestamp(createdAt)
		merged, mergedKnown := parseTimestamp(mergedAt)
		want := createdKnown && mergedKnown && !merged.Before(created) && merged.Sub(created) <= time.Hour

		if got := mergedFast(createdAt, mergedAt); got != want {
			t.Fatalf("opened %q, merged %q: fast %v, want %v", createdAt, mergedAt, got, want)
		}
	}
}
