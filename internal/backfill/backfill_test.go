package backfill

import (
	"reflect"
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

func TestRun_WalksEventsAndPipelinesThroughTheProcessor(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()
	processor := &recorder{}

	report, err := Run(t.Context(), read, conn, processor, &Options{Commits: authoredAll{}})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	want := []activity.Kind{activity.KindPush, activity.KindCommit, activity.KindPipelineRun, activity.KindPipelineSucceeded}
	got := processor.kinds()

	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}

	for i := range want {
		if got[i] != want[i] {
			t.Errorf("activity %d: expected %q, got %q", i, want[i], got[i])
		}
	}

	if report.Projects != 1 || report.Events != 1 || report.Pipelines != 1 {
		t.Errorf("expected 1 project, 1 event and 1 pipeline, got %+v", report)
	}

	if report.CompletedAt.IsZero() {
		t.Error("expected the report to carry a completion time")
	}
}

func TestRun_RecordsTheCompletionWatermark(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	_, err := Run(t.Context(), oneProjectInstance(), conn, &recorder{}, &Options{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	completedAt, found, err := CompletedAt(conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if !found || completedAt.IsZero() {
		t.Error("expected a completion watermark so the app knows the cold start is over")
	}

	saved, err := loadProgress(conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if !reflect.DeepEqual(saved, progress{}) {
		t.Errorf("expected the in-flight cursor to be cleared on completion, got %+v", saved)
	}
}

func TestRun_DoesNothingOnceHistoryHasBeenWalked(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()

	_, err := Run(t.Context(), read, conn, &recorder{}, &Options{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	second := &recorder{}

	report, err := Run(t.Context(), read, conn, second, &Options{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if !report.AlreadyComplete {
		t.Errorf("expected the second run to report history as already walked, got %+v", report)
	}

	if len(second.events) != 0 {
		t.Errorf("expected a restart not to re-walk a finished instance, got %d activities", len(second.events))
	}
}

func TestRun_ForceReWalksAFinishedInstance(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()

	_, err := Run(t.Context(), read, conn, &recorder{}, &Options{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	second := &recorder{}

	report, err := Run(t.Context(), read, conn, second, &Options{Force: true})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.AlreadyComplete {
		t.Error("expected force to override the completion watermark")
	}

	if len(second.events) == 0 {
		t.Error("expected the forced run to walk the instance again")
	}
}
