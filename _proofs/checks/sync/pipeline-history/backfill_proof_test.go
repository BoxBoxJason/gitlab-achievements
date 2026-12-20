//proof:target internal/backfill

package backfill

import (
	"maps"
	"math/rand/v2"
	"strconv"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// pipelineWalkLookup is `lookup` of the model: how the newest finished
// pipeline of ref below id ended, in an oldest-first history.
func pipelineWalkLookup(history []*gitlab.Pipeline, ref string, id int64) gitlab.BuildStateValue {
	var outcome gitlab.BuildStateValue

	for _, pipeline := range history {
		if pipeline.ID < id && pipeline.Ref == ref && (pipeline.Status == "success" || pipeline.Status == "failed") {
			outcome = gitlab.BuildStateValue(pipeline.Status)
		}
	}

	return outcome
}

// pipelineWalkFixes returns the keys of the fixed-pipeline activities a backfill counts.
func pipelineWalkFixes(t *testing.T, read *fakeReader, since time.Time) map[string]bool {
	t.Helper()

	processor := &recorder{}

	_, err := Run(t.Context(), read, testConn(t), processor, &Options{Since: since})
	if err != nil {
		t.Fatal(err)
	}

	fixes := map[string]bool{}

	for _, event := range processor.events {
		if event.Kind == activity.KindPipelineFixed {
			fixes[event.DedupKey] = true
		}
	}

	return fixes
}

// TestProofPipelineWalk checks PIPE-2, the outcome recordOutcome tracks
// before each pipeline is the lookup's, and PIPE-4, bounding the walk by
// BACKFILL_SINCE counts the fixes a full walk counts from then on.
func TestProofPipelineWalk(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(39, 40))
	base := time.Date(2024, time.May, 3, 0, 0, 0, 0, time.UTC)
	statuses := []string{"success", "failed", "canceled", "skipped", "running"}
	refs := []string{"main", "dev", "release"}

	for run := range 200 {
		var history []*gitlab.Pipeline

		for i := range 40 {
			createdAt := base.Add(time.Duration(i) * time.Hour)
			history = append(history, &gitlab.Pipeline{
				ID: int64(100 + i), ProjectID: 1, Ref: refs[random.IntN(len(refs))], Status: statuses[random.IntN(len(statuses))],
				CreatedAt: &createdAt, User: &gitlab.BasicUser{ID: 10, Username: "alice"},
			})
		}

		outcomes := map[string]gitlab.BuildStateValue{}

		for _, pipeline := range history {
			if got, want := outcomes[pipeline.Ref], pipelineWalkLookup(history, pipeline.Ref, pipeline.ID); got != want {
				t.Fatalf("run %d: before pipeline %d the walk tracked %q, the lookup %q", run, pipeline.ID, got, want)
			}

			recordOutcome(outcomes, pipeline)
		}

		read := oneProjectInstance()
		read.events = nil
		read.pipelines[1] = history
		read.previous = map[int64]gitlab.BuildStateValue{}

		for _, pipeline := range history {
			if outcome := pipelineWalkLookup(history, pipeline.Ref, pipeline.ID); outcome != "" {
				read.previous[pipeline.ID] = outcome
			}
		}

		full := pipelineWalkFixes(t, read, time.Time{})
		since := base.Add(time.Duration(random.IntN(41)) * time.Hour)

		want := map[string]bool{}

		for _, pipeline := range history {
			key := "pipeline:" + strconv.FormatInt(pipeline.ID, 10) + ":" + string(activity.KindPipelineFixed)
			if !pipeline.CreatedAt.Before(since) && full[key] {
				want[key] = true
			}
		}

		if got := pipelineWalkFixes(t, read, since); !maps.Equal(got, want) {
			t.Fatalf("run %d: since %s counted fixes %v, the full walk %v", run, since, got, want)
		}
	}
}
