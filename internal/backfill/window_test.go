package backfill

import (
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
)

func TestRun_SkipsAPipelineWithoutATriggeringUser(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	read.pipelines[1][0].User = nil
	processor := &recorder{}

	report, err := Run(t.Context(), read, conn, processor, &Options{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	for _, event := range processor.events {
		if event.Kind == activity.KindPipelineRun {
			t.Errorf("expected a pipeline nobody triggered to credit no one, got %+v", event)
		}
	}

	if report.Projects != 1 {
		t.Errorf("expected the project to finish, got %+v", report)
	}
}

func TestRun_PropagatesProcessorFailures(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	_, err := Run(t.Context(), oneProjectInstance(), conn, &recorder{err: errors.New("database is gone")}, &Options{})
	if err == nil {
		t.Fatal("expected an engine failure to stop the walk, got nil")
	}
}

func TestRun_StopsWhenTheProjectListingFails(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	read.projectsErr = statusErr(http.StatusInternalServerError)

	_, err := Run(t.Context(), read, conn, &recorder{}, &Options{})
	if err == nil {
		t.Fatal("expected an unusable project listing to fail the run, got nil")
	}
}

func TestRun_RequestsKeysetPaginatedProjectsInIDOrder(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()

	_, err := Run(t.Context(), read, conn, &recorder{}, &Options{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	opt := read.projectsOpt.ListOptions

	if opt.Pagination != eventsapi.KeysetPagination || opt.OrderBy != "id" || opt.Sort != "asc" {
		t.Errorf("expected keyset pagination in ascending ID order, which is what makes the cursor resumable, got %+v", opt)
	}
}

func TestRun_SkipsProjectsInPersonalNamespaces(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()
	read.projects = []*gitlab.Project{userProject(1)}
	processor := &recorder{}

	report, err := Run(t.Context(), read, conn, processor, &Options{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(processor.events) != 0 {
		t.Errorf("expected a personal-namespace project to contribute no activity, got %v", processor.kinds())
	}

	if report.Projects != 0 || report.ProjectsSkipped != 1 {
		t.Errorf("expected the project to be skipped, got %+v", report)
	}
}

func TestRun_SkipsProjectsWithNoNamespaceReported(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()
	read.projects = []*gitlab.Project{{ID: 1}}
	processor := &recorder{}

	_, err := Run(t.Context(), read, conn, processor, &Options{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(processor.events) != 0 {
		t.Errorf("expected a project with no namespace to be skipped rather than assumed group-owned, got %v", processor.kinds())
	}
}

func TestRun_StopsAtTheCeilingWhereLiveIngestionTakesOver(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()

	// The fixture's event and pipeline are both dated 2024-05-03T10:00Z, so
	// a ceiling an hour earlier leaves the walk nothing to count.
	ceiling := time.Date(2024, time.May, 3, 9, 0, 0, 0, time.UTC)
	processor := &recorder{}

	_, err := Run(t.Context(), read, conn, processor, &Options{Until: ceiling, Commits: authoredAll{}})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(processor.events) != 0 {
		t.Errorf("expected activity at or after the ceiling to be left to live ingestion, got %v", processor.kinds())
	}
}

func TestRun_CountsActivityBelowTheCeiling(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()

	processor := &recorder{}

	ceiling := time.Date(2024, time.May, 4, 0, 0, 0, 0, time.UTC)

	_, err := Run(t.Context(), read, conn, processor, &Options{Until: ceiling, Commits: authoredAll{}})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	want := []activity.Kind{activity.KindPush, activity.KindCommit, activity.KindPipelineRun, activity.KindPipelineSucceeded}
	if len(processor.kinds()) != len(want) {
		t.Errorf("expected %v below the ceiling, got %v", want, processor.kinds())
	}
}

func TestRun_CountsActivityWhoseDateGitLabDidNotReport(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()
	read.events[1][0].CreatedAt = ""
	processor := &recorder{}

	ceiling := time.Date(2024, time.May, 3, 9, 0, 0, 0, time.UTC)

	_, err := Run(t.Context(), read, conn, processor, &Options{Until: ceiling, Commits: authoredAll{}})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	// An undated record can't be placed relative to the ceiling. Counting it
	// here is the choice that keeps it from falling out of both paths.
	if len(processor.events) == 0 {
		t.Error("expected an undated event to be counted rather than dropped by the ceiling")
	}
}

func TestRun_DropsPipelinesCreatedBeforeTheLookBackWindow(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	read := oneProjectInstance()
	read.projects[0].PathWithNamespace = "team/app"
	old := time.Date(2023, time.December, 1, 0, 0, 0, 0, time.UTC)
	read.pipelines[1] = append([]*gitlab.Pipeline{{
		ID: 400, ProjectID: 1, Status: "success", CreatedAt: &old,
		User: &gitlab.BasicUser{ID: 10, Username: "alice"},
	}}, read.pipelines[1]...)

	processor := &recorder{}
	since := time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)

	report, err := Run(t.Context(), read, conn, processor, &Options{Since: since})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Pipelines != 1 {
		t.Errorf("expected only the pipeline created in the window, got %d", report.Pipelines)
	}

	if read.pipelinesPath[1] != "team/app" {
		t.Errorf("expected pipelines listed by the project's path, got %q", read.pipelinesPath[1])
	}
}

func TestRun_CountsNoEventBeforeSince(t *testing.T) {
	t.Parallel()

	read := oneProjectInstance()
	read.pipelines = nil
	processor := &recorder{}

	// The push is at 10:00 on the day the window opens at noon.
	since := time.Date(2024, time.May, 3, 12, 0, 0, 0, time.UTC)

	_, err := Run(t.Context(), read, testConn(t), processor, &Options{Since: since})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(processor.events) != 0 {
		t.Errorf("expected nothing counted, got %+v", processor.events)
	}
}

func TestRun_CountsAFixWhoseFailurePredatesSince(t *testing.T) {
	t.Parallel()

	read := oneProjectInstance()
	read.events = nil
	read.pipelines[1][0].Ref = "main"
	read.previous = map[int64]gitlab.BuildStateValue{500: gitlab.Failed}
	processor := &recorder{}

	since := time.Date(2024, time.May, 3, 0, 0, 0, 0, time.UTC)

	_, err := Run(t.Context(), read, testConn(t), processor, &Options{Since: since})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	fixed := slices.ContainsFunc(processor.events, func(event activity.Event) bool {
		return event.Kind == activity.KindPipelineFixed
	})
	if !fixed {
		t.Errorf("expected the passing pipeline to count as a fix, got %+v", processor.events)
	}
}
