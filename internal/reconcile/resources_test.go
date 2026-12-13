package reconcile

import (
	"slices"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

func TestCompletedAt_RejectsAnUnreadableWatermark(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	if err := conn.Create(&appdb.SyncState{Key: completedStateKey, Value: "yesterday"}).Error; err != nil {
		t.Fatalf("failed to seed the watermark: %v", err)
	}

	if _, _, err := CompletedAt(conn); err == nil {
		t.Error("expected an unparseable watermark to be reported rather than treated as absent")
	}
}

func TestRun_CreditsMergesInTheWindowToTheirAuthors(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	inWindow := startedAt.Add(-time.Hour)
	beforeWindow := startedAt.Add(-30 * 24 * time.Hour)

	read := oneProjectInstance()
	read.merged = map[int64][]*gitlab.BasicMergeRequest{
		1: {
			{ID: 54, ProjectID: 1, MergedAt: &beforeWindow, Author: &gitlab.BasicUser{ID: 99}},
			{ID: 55, ProjectID: 1, MergedAt: &inWindow, Author: &gitlab.BasicUser{ID: 99}},
		},
	}

	processor := &recorder{}

	report, err := runPass(t, read, conn, processor)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var landed []string

	for _, event := range processor.events {
		if event.Kind == activity.KindMergeRequestLanded {
			landed = append(landed, event.DedupKey)
		}
	}

	if len(landed) != 1 || landed[0] != "merge_request:55:landed" {
		t.Errorf("expected only the merge in the window, got %v", landed)
	}

	if report.MergeRequests != 1 {
		t.Errorf("expected 1 merge request in the report, got %d", report.MergeRequests)
	}

	opt := read.mergedOpt[1]
	if opt.State == nil || *opt.State != "merged" || opt.UpdatedAfter == nil || !opt.UpdatedAfter.Equal(report.Since) {
		t.Errorf("expected merged merge requests updated in the window to be asked for, got %+v", opt)
	}
}

func TestRun_ReReadsReleasesUntilTheFirstOneBeforeTheWindow(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	at := func(ago time.Duration) *time.Time {
		moment := startedAt.Add(-ago)

		return &moment
	}

	author := gitlab.BasicUser{ID: 10, Username: "alice"}

	read := oneProjectInstance()
	read.releases = map[int64][]*gitlab.Release{
		// Newest first, as asked for.
		1: {
			{TagName: "v1.1", CreatedAt: at(time.Hour), Author: author},
			{TagName: "v1.0", CreatedAt: at(30 * 24 * time.Hour), Author: author},
			{TagName: "v0.9", CreatedAt: at(time.Minute), Author: author},
		},
	}

	processor := &recorder{}

	report, err := runPass(t, read, conn, processor)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var keys []string

	for _, event := range processor.events {
		if event.Kind == activity.KindReleasePublished {
			keys = append(keys, event.DedupKey)
		}
	}

	// v0.9 is out of order on purpose: the listing stops at v1.0, so a
	// release past it is never looked at.
	if len(keys) != 1 || keys[0] != "release:1:v1.1" || report.Releases != 1 {
		t.Errorf("expected only v1.1, got %v (%d in the report)", keys, report.Releases)
	}
}

func TestRun_CountsAPassAfterAFailureAsAFix(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	read.pipelines[1][0].Ref = "main"
	read.previous = map[int64]gitlab.BuildStateValue{500: gitlab.Failed}

	processor := &recorder{}

	if _, err := runPass(t, read, conn, processor); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var fixes []string

	for _, event := range processor.events {
		if event.Kind == activity.KindPipelineFixed {
			fixes = append(fixes, event.DedupKey)
		}
	}

	if len(fixes) != 1 || fixes[0] != "pipeline:500:pipeline_fixed" {
		t.Errorf("expected pipeline 500 to count as a fix, got %v", fixes)
	}
}

func TestRun_AsksAboutPredecessorsOnlyForPassingPipelines(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	read.pipelines[1][0].Ref = "main"
	read.pipelines[1][0].Status = "failed"

	if _, err := runPass(t, read, conn, &recorder{}); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(read.lookups) != 0 {
		t.Errorf("expected no lookup for a failed pipeline, got %v", read.lookups)
	}
}

func TestRun_LooksUpPredecessorsOncePerRef(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	template := read.pipelines[1][0]
	read.pipelines[1] = nil

	for id, ref := range map[int64]string{500: "main", 501: "main", 502: "dev", 503: "main"} {
		pipeline := *template
		pipeline.ID, pipeline.Ref = id, ref
		read.pipelines[1] = append(read.pipelines[1], &pipeline)
	}

	read.previous = map[int64]gitlab.BuildStateValue{503: gitlab.Failed}

	processor := &recorder{}

	if _, err := runPass(t, read, conn, processor); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(read.lookupRefs) != 2 || read.lookupRefs[0] != "dev" || read.lookupRefs[1] != "main" {
		t.Errorf("expected one lookup for dev and one for main, got %v", read.lookupRefs)
	}

	var fixes []string

	for _, event := range processor.events {
		if event.Kind == activity.KindPipelineFixed {
			fixes = append(fixes, event.DedupKey)
		}
	}

	if len(fixes) != 1 || fixes[0] != "pipeline:503:pipeline_fixed" {
		t.Errorf("expected only pipeline 503 to count as a fix, got %v", fixes)
	}
}

func TestRun_ProcessesPipelinesOldestFirst(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	template := read.pipelines[1][0]
	read.pipelines[1] = nil

	// Listed newest first, as GraphQL returns them.
	for _, id := range []int64{503, 502, 501} {
		pipeline := *template
		pipeline.ID, pipeline.Ref = id, map[int64]string{501: "main", 502: "dev", 503: "main"}[id]
		read.pipelines[1] = append(read.pipelines[1], &pipeline)
	}

	read.previous = map[int64]gitlab.BuildStateValue{501: gitlab.Failed, 502: gitlab.Failed, 503: gitlab.Failed}

	processor := &recorder{}

	if _, err := runPass(t, read, conn, processor); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var pipelines, fixes []string

	for _, event := range processor.events {
		if event.Kind == activity.KindPipelineFixed {
			fixes = append(fixes, event.DedupKey)
		}

		if event.Kind == activity.KindPipelineSucceeded {
			pipelines = append(pipelines, event.DedupKey)
		}
	}

	wantPipelines := []string{"pipeline:501:pipeline_succeeded", "pipeline:502:pipeline_succeeded", "pipeline:503:pipeline_succeeded"}
	wantFixes := []string{"pipeline:501:pipeline_fixed", "pipeline:502:pipeline_fixed", "pipeline:503:pipeline_fixed"}

	if !slices.Equal(pipelines, wantPipelines) || !slices.Equal(fixes, wantFixes) {
		t.Errorf("expected pipelines %v and fixes %v, got %v and %v", wantPipelines, wantFixes, pipelines, fixes)
	}
}
