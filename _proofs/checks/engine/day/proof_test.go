//proof:target internal/engine

package engine

import (
	"math/rand/v2"
	"strconv"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// TestProofDay checks ENG-TZ-1 and ENG-TZ-2: the same instants, reported in
// different producer offsets, give the same activity-day rows in every
// configured zone, namely the instants' dates and hours there.
func TestProofDay(t *testing.T) {
	t.Parallel()

	zones := []string{"UTC", "Europe/Paris", "America/St_Johns", "Pacific/Chatham", "Pacific/Kiritimati", "America/Adak"}
	offsets := []int{0, -12 * 3600, -9*3600 - 30*60, 5*3600 + 45*60, 14 * 3600}
	random := rand.New(rand.NewPCG(5, 6))
	base := time.Date(2024, time.March, 20, 0, 0, 0, 0, time.UTC)

	instants := make([]time.Time, 60)
	for i := range instants {
		instants[i] = base.Add(time.Duration(random.IntN(400*24*3600)) * time.Second)
	}

	for _, name := range zones {
		location, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}

		want := map[string][2]bool{}

		for _, instant := range instants {
			local := instant.In(location)
			date := local.Format(time.DateOnly)
			flags := want[date]
			want[date] = [2]bool{flags[0] || local.Hour() < 5, flags[1] || (local.Hour() >= 5 && local.Hour() < 8)}
		}

		for _, offset := range offsets {
			producer := time.FixedZone("producer", offset)
			engine := New(testConn(t), WithLocation(location))

			for i, instant := range instants {
				err = engine.Process(t.Context(), &activity.Event{
					OccurredAt: instant.In(producer),
					Kind:       activity.KindComment,
					DedupKey:   "tz:" + strconv.Itoa(i),
					ActorID:    1,
					ProjectID:  1,
				})
				if err != nil {
					t.Fatal(err)
				}
			}

			var rows []db.ActivityDay

			engine.conn.Find(&rows)

			got := map[string][2]bool{}
			for _, row := range rows {
				got[row.Date] = [2]bool{row.NightOwl, row.EarlyBird}
			}

			if len(got) != len(want) {
				t.Fatalf("%s, producer offset %ds: %d days, want %d", name, offset, len(got), len(want))
			}

			for date, flags := range want {
				if got[date] != flags {
					t.Fatalf("%s, producer offset %ds: %s has flags %v, want %v", name, offset, date, got[date], flags)
				}
			}
		}
	}
}
