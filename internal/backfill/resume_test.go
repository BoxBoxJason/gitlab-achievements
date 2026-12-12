package backfill

import (
	"net/http"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

func TestRun_ResumesAfterTheLastFinishedProject(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	read.projects = []*gitlab.Project{groupProject(1), groupProject(2)}
	read.events[2] = []*gitlab.ProjectEvent{{
		ID: 200, AuthorID: 11, ProjectID: 2, TargetType: "Issue", ActionName: "opened",
		CreatedAt: "2024-05-04T10:00:00Z",
	}}

	if err := saveProgress(conn, &progress{LastProjectID: 1}); err != nil {
		t.Fatalf("failed to seed progress: %v", err)
	}

	processor := &recorder{}

	report, err := Run(t.Context(), read, conn, processor, &Options{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if !report.Resumed {
		t.Error("expected the run to report itself as resumed")
	}

	if read.projectsOpt.IDAfter == nil || *read.projectsOpt.IDAfter != 1 {
		t.Errorf("expected projects to be requested after the last finished one, got %+v", read.projectsOpt.IDAfter)
	}

	if _, walked := read.eventsOpt[1]; walked {
		t.Error("expected the already-finished project not to be walked again")
	}

	if report.Projects != 1 {
		t.Errorf("expected only the remaining project to be walked, got %+v", report)
	}
}

func TestRun_ResumesMidProjectFromTheSavedPhaseAndCursors(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	createdAt := time.Date(2024, time.May, 3, 10, 0, 0, 0, time.UTC)
	alice := &gitlab.BasicUser{ID: 10, Username: "alice"}
	read.pipelines[1] = []*gitlab.Pipeline{
		{ID: 499, ProjectID: 1, Status: "success", CreatedAt: &createdAt, User: alice},
		{ID: 500, ProjectID: 1, Status: "success", CreatedAt: &createdAt, User: alice},
	}

	// Interrupted after the events phase, having already processed
	// pipeline 499.
	seeded := progress{InFlight: map[int64]projectCursor{1: {Phase: phasePipelines, LastPipelineID: 499}}}
	if err := saveProgress(conn, &seeded); err != nil {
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

	var runs []string

	for _, event := range processor.events {
		if event.Kind == activity.KindPipelineRun {
			runs = append(runs, event.DedupKey)
		}
	}

	if len(runs) != 1 || runs[0] != "pipeline:500:pipeline_run" {
		t.Errorf("expected only the unprocessed pipeline to be processed, got %v", runs)
	}
}

func TestRun_ResumedEventsWalkAsksForTheCursorDayOnwards(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()

	if err := saveProgress(conn, &progress{InFlight: map[int64]projectCursor{1: {Phase: phaseEvents, EventsCursor: "2024-05-03"}}}); err != nil {
		t.Fatalf("failed to seed progress: %v", err)
	}

	_, err := Run(t.Context(), read, conn, &recorder{}, &Options{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	after := read.eventsOpt[1].After
	if after == nil {
		t.Fatal("expected the resumed walk to bound the events request")
	}

	// GitLab's "after" filter excludes the date given, so the cursor day
	// itself is re-read (and deduplicated) rather than skipped.
	want := time.Date(2024, time.May, 2, 0, 0, 0, 0, time.UTC)
	if !time.Time(*after).Equal(want) {
		t.Errorf("expected after=%s, got %s", want, time.Time(*after))
	}
}

func TestRun_AppliesTheLookBackWindowServerSide(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()
	since := time.Date(2024, time.January, 10, 0, 0, 0, 0, time.UTC)

	_, err := Run(t.Context(), read, conn, &recorder{}, &Options{Since: since})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	after := read.eventsOpt[1].After
	if after == nil || !time.Time(*after).Equal(since.AddDate(0, 0, -1)) {
		t.Errorf("expected the events request to carry the look-back window, got %v", after)
	}

	updatedAfter := read.pipelinesFilter[1].UpdatedAfter
	if updatedAfter == nil || !updatedAfter.Equal(since) {
		t.Errorf("expected the pipelines request to carry the look-back window, got %v", updatedAfter)
	}
}

func TestRun_WalksTheFullHistoryWhenUnbounded(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()

	_, err := Run(t.Context(), read, conn, &recorder{}, &Options{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if read.eventsOpt[1].After != nil {
		t.Errorf("expected no lower bound on the events request, got %v", read.eventsOpt[1].After)
	}

	if read.pipelinesFilter[1].UpdatedAfter != nil {
		t.Errorf("expected no lower bound on the pipelines request, got %v", read.pipelinesFilter[1].UpdatedAfter)
	}
}

func TestRun_SkipsProjectsItCannotRead(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	read.projects = []*gitlab.Project{groupProject(1), groupProject(2)}
	read.eventsErr = map[int64]error{1: statusErr(http.StatusForbidden)}
	read.events[2] = []*gitlab.ProjectEvent{{
		ID: 200, AuthorID: 11, ProjectID: 2, TargetType: "Issue", ActionName: "opened",
	}}

	processor := &recorder{}

	report, err := Run(t.Context(), read, conn, processor, &Options{})
	if err != nil {
		t.Fatalf("expected an unreadable project not to fail the run, got: %v", err)
	}

	if report.ProjectsSkipped != 1 || report.Projects != 1 {
		t.Errorf("expected 1 skipped and 1 walked project, got %+v", report)
	}

	if len(processor.kinds()) == 0 {
		t.Error("expected the readable project to still be walked")
	}
}

func TestRun_SkipsProjectsDeletedMidWalk(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	read.eventsErr = map[int64]error{1: gitlab.ErrNotFound}

	report, err := Run(t.Context(), read, conn, &recorder{}, &Options{})
	if err != nil {
		t.Fatalf("expected a vanished project not to fail the run, got: %v", err)
	}

	if report.ProjectsSkipped != 1 {
		t.Errorf("expected the vanished project to be skipped, got %+v", report)
	}
}

func TestRun_StopsAndKeepsItsPlaceOnAnInstanceWideFailure(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	read.projects = []*gitlab.Project{groupProject(1), groupProject(2)}
	read.eventsErr = map[int64]error{2: statusErr(http.StatusInternalServerError)}
	read.events[2] = []*gitlab.ProjectEvent{}

	_, err := Run(t.Context(), read, conn, &recorder{}, &Options{})
	if err == nil {
		t.Fatal("expected a server-side failure to stop the walk, got nil")
	}

	_, found, completionErr := CompletedAt(conn)
	if completionErr != nil {
		t.Fatalf("expected no error, got: %v", completionErr)
	}

	if found {
		t.Error("expected an interrupted walk not to claim completion")
	}

	saved, progressErr := loadProgress(conn)
	if progressErr != nil {
		t.Fatalf("expected no error, got: %v", progressErr)
	}

	if saved.LastProjectID != 1 {
		t.Errorf("expected the finished project to be recorded so a retry resumes after it, got %+v", saved)
	}
}
