package gitlabclient

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// pipelinesServer answers every pipeline listing with body, recording the
// query it was asked.
func pipelinesServer(t *testing.T, body string, query *string) *ReadClient {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*query = r.URL.RawQuery

		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(body)); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)

	client, err := NewReadClient(server.URL, "token")
	if err != nil {
		t.Fatalf("failed to build client: %v", err)
	}

	return client
}

func TestLastPipelineOutcome_SkipsNewerAndUnfinishedPipelines(t *testing.T) {
	t.Parallel()

	var query string

	// Newest first, as asked for: 12 is the pipeline being judged and 11 is
	// newer than nothing it matters to; 10 was canceled and says nothing.
	client := pipelinesServer(t, `[
		{"id": 12, "ref": "main", "status": "success"},
		{"id": 10, "ref": "main", "status": "canceled"},
		{"id": 9, "ref": "main", "status": "failed"},
		{"id": 8, "ref": "main", "status": "success"}
	]`, &query)

	got, err := client.LastPipelineOutcome(1, "main", 12)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if got != gitlab.Failed {
		t.Errorf("expected pipeline 9's failure, got %q", got)
	}

	for _, want := range []string{"ref=main", "order_by=id", "sort=desc"} {
		if !strings.Contains(query, want) {
			t.Errorf("expected the listing to ask for %s, got %q", want, query)
		}
	}
}

func TestLastPipelineOutcome_ReportsNothingWithoutAFinishedPredecessor(t *testing.T) {
	t.Parallel()

	var query string

	client := pipelinesServer(t, `[{"id": 12, "ref": "main", "status": "success"}, {"id": 11, "ref": "main", "status": "skipped"}]`, &query)

	got, err := client.LastPipelineOutcome(1, "main", 12)
	if err != nil || got != "" {
		t.Errorf("expected no outcome, got %q (%v)", got, err)
	}
}

func TestLastPipelineOutcomes_AnswersEveryPipelineFromOneListing(t *testing.T) {
	t.Parallel()

	var query string

	// Newest first: 20 and 14 are the passing pipelines being judged.
	client := pipelinesServer(t, `[
		{"id": 20, "ref": "main", "status": "success"},
		{"id": 18, "ref": "main", "status": "running"},
		{"id": 16, "ref": "main", "status": "failed"},
		{"id": 14, "ref": "main", "status": "success"},
		{"id": 12, "ref": "main", "status": "canceled"},
		{"id": 10, "ref": "main", "status": "success"}
	]`, &query)

	got, err := client.LastPipelineOutcomes(1, "main", []int64{14, 20, 14, 10})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	want := map[int64]gitlab.BuildStateValue{20: gitlab.Failed, 14: gitlab.Success}
	if len(got) != len(want) || got[20] != want[20] || got[14] != want[14] {
		t.Errorf("expected %v, got %v", want, got)
	}

	if !strings.Contains(query, "per_page=100") {
		t.Errorf("expected full pages for several pipelines, got %q", query)
	}
}

func TestLastPipelineOutcomes_GivesUpAfterTheScanBound(t *testing.T) {
	t.Parallel()

	var (
		query string
		body  strings.Builder
	)

	body.WriteString(`[{"id": 100, "ref": "main", "status": "success"}`)

	for id := 99; id > 99-previousPipelineScan; id-- {
		body.WriteString(`, {"id": `)
		body.WriteString(strconv.Itoa(id))
		body.WriteString(`, "ref": "main", "status": "skipped"}`)
	}

	body.WriteString(`, {"id": 1, "ref": "main", "status": "failed"}]`)

	client := pipelinesServer(t, body.String(), &query)

	got, err := client.LastPipelineOutcomes(1, "main", []int64{100})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(got) != 0 {
		t.Errorf("expected no outcome past %d unfinished pipelines, got %v", previousPipelineScan, got)
	}
}

func TestLastPipelineOutcomes_AsksNothingWithoutPipelines(t *testing.T) {
	t.Parallel()

	var query string

	client := pipelinesServer(t, `[]`, &query)

	got, err := client.LastPipelineOutcomes(1, "main", nil)
	if err != nil || len(got) != 0 || query != "" {
		t.Errorf("expected no request and no outcome, got %v (%v, query %q)", got, err, query)
	}
}
