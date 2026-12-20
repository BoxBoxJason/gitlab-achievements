//proof:target internal/gitlabclient

package gitlabclient

import (
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// pipelineHistoryStatuses are the statuses a random history draws from.
var pipelineHistoryStatuses = []string{"success", "failed", "canceled", "skipped", "running", "pending"}

// pipelineHistoryLookup is `lookup` of the model: how the newest finished
// pipeline below id ended, in a newest-first history.
func pipelineHistoryLookup(history []gitlab.PipelineInfo, id int64) gitlab.BuildStateValue {
	for _, pipeline := range history {
		if pipeline.ID < id && (pipeline.Status == "success" || pipeline.Status == "failed") {
			return gitlab.BuildStateValue(pipeline.Status)
		}
	}

	return ""
}

// TestProofPipelineHistory checks PIPE-1 and PIPE-3: over random histories
// served in pages, LastPipelineOutcomes answers each ID asked about with the
// newest finished pipeline below it, however many are unfinished.
func TestProofPipelineHistory(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(37, 38))

	var history []gitlab.PipelineInfo

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		page = max(page, 1)

		first := min((page-1)*perPage, len(history))
		last := min(first+perPage, len(history))

		if last < len(history) {
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
		}

		w.Header().Set("Content-Type", "application/json")

		err := json.NewEncoder(w).Encode(history[first:last])
		if err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)

	client, err := NewReadClient(server.URL, "token")
	if err != nil {
		t.Fatal(err)
	}

	for run := range 150 {
		history = history[:0]
		id := int64(500 + random.IntN(500))

		for id > 1 && len(history) < 250 {
			id -= 1 + random.Int64N(3)
			history = append(history, gitlab.PipelineInfo{ID: id, Ref: "main", Status: pipelineHistoryStatuses[random.IntN(len(pipelineHistoryStatuses))]})
		}

		asked := make([]int64, 1+random.IntN(6))
		for i := range asked {
			asked[i] = random.Int64N(1100)
		}

		outcomes, err := client.LastPipelineOutcomes(1, "main", asked)
		if err != nil {
			t.Fatal(err)
		}

		for _, before := range asked {
			if want := pipelineHistoryLookup(history, before); outcomes[before] != want {
				t.Fatalf("run %d: the pipeline before %d ended %q, want %q", run, before, outcomes[before], want)
			}
		}
	}
}
