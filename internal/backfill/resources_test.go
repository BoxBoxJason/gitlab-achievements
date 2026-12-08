package backfill

import (
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

func mergedMR(id int64, mergedAt time.Time) *gitlab.BasicMergeRequest {
	return &gitlab.BasicMergeRequest{
		ID: id, ProjectID: 1, MergedAt: &mergedAt,
		Author: &gitlab.BasicUser{ID: 99, Username: "carol"},
	}
}

func TestRun_CreditsMergedMergeRequestsToTheirAuthors(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	read.merged = map[int64][]*gitlab.BasicMergeRequest{
		1: {mergedMR(55, time.Date(2024, time.May, 3, 12, 0, 0, 0, time.UTC))},
	}

	processor := &recorder{}

	report, err := Run(t.Context(), read, conn, processor, &Options{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var landed []activity.Event

	for _, event := range processor.events {
		if event.Kind == activity.KindMergeRequestLanded {
			landed = append(landed, event)
		}
	}

	if len(landed) != 1 || landed[0].ActorID != 99 {
		t.Fatalf("expected one landing for the author, got %+v", landed)
	}

	if report.MergeRequests != 1 {
		t.Errorf("expected the report to count 1 merge request, got %d", report.MergeRequests)
	}

	opt := read.mergedOpt[1]
	if opt.State == nil || *opt.State != "merged" {
		t.Errorf("expected only merged merge requests to be asked for, got %+v", opt.State)
	}
}

func TestRun_ResumesIntoTheMergeRequestsPhaseWithoutRewalkingTheOthers(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	read.merged = map[int64][]*gitlab.BasicMergeRequest{
		1: {mergedMR(55, time.Date(2024, time.May, 3, 12, 0, 0, 0, time.UTC))},
	}

	seeded := progress{Phase: phaseMergeRequests, CurrentProjectID: 1}
	if err := saveProgress(conn, seeded); err != nil {
		t.Fatalf("failed to seed progress: %v", err)
	}

	processor := &recorder{}

	_, err := Run(t.Context(), read, conn, processor, &Options{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if _, walked := read.eventsOpt[1]; walked {
		t.Error("expected the finished events phase not to be re-fetched")
	}

	if _, walked := read.pipelinesOpt[1]; walked {
		t.Error("expected the finished pipelines phase not to be re-fetched")
	}

	if len(processor.events) != 1 || processor.events[0].Kind != activity.KindMergeRequestLanded {
		t.Errorf("expected only the landing, got %v", processor.kinds())
	}
}

func TestRun_LeavesMergesOutsideTheWindowToTheirOwners(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	since := time.Date(2024, time.May, 1, 0, 0, 0, 0, time.UTC)
	until := time.Date(2024, time.May, 10, 0, 0, 0, 0, time.UTC)

	read := oneProjectInstance()
	read.merged = map[int64][]*gitlab.BasicMergeRequest{
		1: {
			mergedMR(54, since.AddDate(0, 0, -1)),
			mergedMR(55, since.AddDate(0, 0, 1)),
			mergedMR(56, until),
		},
	}

	processor := &recorder{}

	_, err := Run(t.Context(), read, conn, processor, &Options{Since: since, Until: until})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var keys []string

	for _, event := range processor.events {
		if event.Kind == activity.KindMergeRequestLanded {
			keys = append(keys, event.DedupKey)
		}
	}

	if len(keys) != 1 || keys[0] != "merge_request:55:landed" {
		t.Errorf("expected only the merge inside the window, got %v", keys)
	}

	if opt := read.mergedOpt[1]; opt.UpdatedAfter == nil || !opt.UpdatedAfter.Equal(since) {
		t.Errorf("expected the window's floor applied server-side, got %v", opt.UpdatedAfter)
	}
}

func release(tag string, createdAt time.Time) *gitlab.Release {
	return &gitlab.Release{TagName: tag, CreatedAt: &createdAt, Author: gitlab.BasicUser{ID: 10, Username: "alice"}}
}

func TestRun_CreditsReleasesInTheWindowToTheirAuthors(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	since := time.Date(2024, time.May, 1, 0, 0, 0, 0, time.UTC)
	until := time.Date(2024, time.May, 10, 0, 0, 0, 0, time.UTC)

	read := oneProjectInstance()
	read.releases = map[int64][]*gitlab.Release{
		1: {release("v0.9", since.AddDate(0, 0, -1)), release("v1.0", since.AddDate(0, 0, 1)), release("v1.1", until)},
	}

	processor := &recorder{}

	report, err := Run(t.Context(), read, conn, processor, &Options{Since: since, Until: until})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var keys []string

	for _, event := range processor.events {
		if event.Kind == activity.KindReleasePublished {
			keys = append(keys, event.DedupKey)
		}
	}

	if len(keys) != 1 || keys[0] != "release:1:v1.0" {
		t.Errorf("expected only the release inside the window, got %v", keys)
	}

	if report.Releases != 1 {
		t.Errorf("expected 1 release in the report, got %d", report.Releases)
	}
}

// pipelineRun is one pipeline on ref, both as the listing reports it and as
// its detail does.
func pipelineRun(read *fakeReader, id int64, ref, status string) {
	createdAt := time.Date(2024, time.May, 3, 10, 0, 0, 0, time.UTC)

	read.pipelines[1] = append(read.pipelines[1], &gitlab.PipelineInfo{ID: id, ProjectID: 1, Ref: ref, Status: status})
	read.details[id] = &gitlab.Pipeline{
		ID: id, ProjectID: 1, Ref: ref, Status: status, CreatedAt: &createdAt,
		User: &gitlab.BasicUser{ID: 10, Username: "alice"},
	}
}

func fixKeys(events []activity.Event) []string {
	var keys []string

	for _, event := range events {
		if event.Kind == activity.KindPipelineFixed {
			keys = append(keys, event.DedupKey)
		}
	}

	return keys
}

func TestRun_CountsAPassAfterAFailureOnTheSameRefAsAFix(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	read.pipelines[1] = nil

	pipelineRun(read, 501, "main", "failed")
	pipelineRun(read, 502, "feature", "success") // another ref
	pipelineRun(read, 503, "main", "canceled")   // says nothing
	pipelineRun(read, 504, "main", "success")    // the fix
	pipelineRun(read, 505, "main", "success")    // already green

	processor := &recorder{}

	if _, err := Run(t.Context(), read, conn, processor, &Options{}); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if keys := fixKeys(processor.events); len(keys) != 1 || keys[0] != "pipeline:504:pipeline_fixed" {
		t.Errorf("expected only pipeline 504 to count as a fix, got %v", keys)
	}
}

func TestRun_AResumedWalkStillKnowsHowTheRefsLastPipelineEnded(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	read.pipelines[1] = nil

	pipelineRun(read, 501, "main", "failed")
	pipelineRun(read, 502, "main", "success")

	// Interrupted right after processing the failure.
	seeded := progress{Phase: phasePipelines, CurrentProjectID: 1, LastPipelineID: 501}
	if err := saveProgress(conn, seeded); err != nil {
		t.Fatalf("failed to seed progress: %v", err)
	}

	processor := &recorder{}

	if _, err := Run(t.Context(), read, conn, processor, &Options{}); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if keys := fixKeys(processor.events); len(keys) != 1 || keys[0] != "pipeline:502:pipeline_fixed" {
		t.Errorf("expected the re-listed failure to make 502 a fix, got %v", keys)
	}
}

func TestRun_KeysWikiPagesOnThePathTheProjectWasListedUnder(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	read.projects[0].PathWithNamespace = "team/app"
	read.events[1] = append(read.events[1], &gitlab.ProjectEvent{
		ID: 101, AuthorID: 10, AuthorUsername: "alice", ProjectID: 1,
		TargetType: "WikiPage::Meta", ActionName: "created", CreatedAt: "2024-05-03T11:00:00Z",
		WikiPage: &gitlab.EventWikiPage{Slug: "home"},
	})

	processor := &recorder{}

	if _, err := Run(t.Context(), read, conn, processor, &Options{}); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var keys []string

	for _, event := range processor.events {
		if event.Kind == activity.KindWikiPageCreated {
			keys = append(keys, event.DedupKey)
		}
	}

	if len(keys) != 1 || keys[0] != "wiki_page:team/app:home" {
		t.Errorf("expected the page keyed on the project's path, got %v", keys)
	}
}
