//proof:target internal/backfill

package backfill

import (
	"iter"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// TestProofBackfillWatermark checks BACK-1 and BACK-2: over random listings,
// walks finishing in any order, flushes and crashes, every group-owned
// project at or below the saved LastProjectID is finished, the saved
// LastProjectID never decreases, and resuming walks every project.
func TestProofBackfillWatermark(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(33, 34))

	for run := range 200 {
		conn := testConn(t)

		var projects []*gitlab.Project

		for id := int64(1); id <= 40; id++ {
			switch random.IntN(4) {
			case 0:
			case 1:
				projects = append(projects, userProject(id))
			default:
				projects = append(projects, groupProject(id))
			}
		}

		finished := map[int64]bool{}
		saved := int64(0)

		for attempt := 0; ; attempt++ {
			resumed, err := loadProgress(conn)
			if err != nil {
				t.Fatal(err)
			}

			r := newRunner(nil, conn, nil, &Options{}, &resumed)

			var remaining []*gitlab.Project

			for _, project := range projects {
				if project.ID > resumed.LastProjectID {
					remaining = append(remaining, project)
				}
			}

			check := func(step string) {
				stored, loadErr := loadProgress(conn)
				if loadErr != nil {
					t.Fatal(loadErr)
				}

				if stored.LastProjectID < saved {
					t.Fatalf("run %d, %s: LastProjectID went from %d to %d", run, step, saved, stored.LastProjectID)
				}

				saved = stored.LastProjectID

				for _, project := range projects {
					if project.Namespace.Kind == "group" && project.ID <= saved && !finished[project.ID] {
						t.Fatalf("run %d, %s: LastProjectID is %d, project %d is not finished", run, step, saved, project.ID)
					}
				}
			}

			crashed := false

			for !crashed && (len(remaining) > 0 || len(r.pending) > 0) {
				switch op := random.IntN(10); {
				case op < 4 && len(remaining) > 0:
					r.list(remaining[0])
					remaining = remaining[1:]
				case op < 8 && len(r.pending) > 0:
					var ids []int64
					for id := range r.pending {
						ids = append(ids, id)
					}

					id := ids[random.IntN(len(ids))]
					finished[id] = true

					err = r.finish(id, countWalked)
					if err != nil {
						t.Fatal(err)
					}

					check("finish " + strconv.FormatInt(id, 10))
				case op == 8:
					err = r.flush()
					if err != nil {
						t.Fatal(err)
					}

					check("flush")
				default:
					crashed = attempt < 5
				}
			}

			if !crashed {
				break
			}
		}

		for _, project := range projects {
			if project.Namespace.Kind == "group" && !finished[project.ID] {
				t.Fatalf("run %d: project %d was never walked", run, project.ID)
			}
		}
	}
}

// backfillAfterReader answers event listings as GitLab does: only events
// dated, in UTC, after the after filter.
type backfillAfterReader struct {
	*fakeReader
}

func (r backfillAfterReader) ListProjectVisibleEvents(pid any, opt *gitlab.ListProjectVisibleEventsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.ProjectEvent, error] {
	listing := r.fakeReader.ListProjectVisibleEvents(pid, opt, options...)

	return func(yield func(*gitlab.ProjectEvent, error) bool) {
		for event, err := range listing {
			if err == nil && opt.After != nil {
				createdAt, _ := time.Parse(time.RFC3339, event.CreatedAt)
				if createdAt.UTC().Format(time.DateOnly) <= time.Time(*opt.After).Format(time.DateOnly) {
					continue
				}
			}

			if !yield(event, err) {
				return
			}
		}
	}
}

// TestProofBackfillSince checks BACK-3 and BACK-4: over random BACKFILL_SINCE
// values and events in random offsets around it, the walk counts exactly the
// events from BACKFILL_SINCE on.
func TestProofBackfillSince(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(35, 36))
	base := time.Date(2024, time.May, 3, 0, 0, 0, 0, time.UTC)

	for run := range 300 {
		since := base.Add(time.Duration(random.Int64N(int64(48 * time.Hour)))).Truncate(time.Second).
			In(time.FixedZone("", (random.IntN(27*4)-12*4)*15*60))
		read := oneProjectInstance()
		read.pipelines = nil
		read.events[1] = nil
		want := map[string]bool{}

		for i := range 30 {
			at := since.Add(time.Duration(random.Int64N(int64(72*time.Hour))) - 36*time.Hour).Truncate(time.Second)
			sha := "sha" + strconv.Itoa(i)
			read.events[1] = append(read.events[1], &gitlab.ProjectEvent{
				ID: int64(i), AuthorID: 10, ProjectID: 1, ActionName: "pushed to",
				CreatedAt: at.In(time.FixedZone("", (random.IntN(27*4)-12*4)*15*60)).Format(time.RFC3339),
				PushData:  gitlab.ProjectEventPushData{Action: "pushed", RefType: "branch", Ref: "main", CommitTo: sha, CommitCount: 1},
			})

			if !at.Before(since) {
				want[sha] = true
			}
		}

		processor := &recorder{}

		_, err := Run(t.Context(), backfillAfterReader{read}, testConn(t), processor, &Options{Since: since})
		if err != nil {
			t.Fatal(err)
		}

		got := map[string]bool{}

		for _, event := range processor.events {
			if event.Kind == activity.KindPush {
				fields := strings.Split(event.DedupKey, ":")
				got[fields[3]] = true
			}
		}

		if len(got) != len(want) {
			t.Fatalf("run %d: since %s counted %d events, want %d", run, since, len(got), len(want))
		}

		for sha := range want {
			if !got[sha] {
				t.Fatalf("run %d: since %s, %s was not counted", run, since, sha)
			}
		}
	}
}
