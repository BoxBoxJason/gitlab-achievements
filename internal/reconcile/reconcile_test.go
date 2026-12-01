package reconcile

import (
	"errors"
	"net/http"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

const testLookback = 48 * time.Hour

func TestRun_ReReadsRecentActivity(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()
	processor := &recorder{}

	report, err := runPass(t, read, conn, processor)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Projects != 1 || report.Events != 1 || report.Pipelines != 1 {
		t.Errorf("expected one project, event, and pipeline, got %+v", report)
	}

	// The keys are the webhook path's, which is the whole point: a pass
	// over a window live ingestion covered correctly must be a no-op.
	want := []string{
		"push:1:refs/heads/main:abc:push",
		"push:1:refs/heads/main:abc:commit",
		"pipeline:500:pipeline_run",
		"pipeline:500:pipeline_succeeded",
	}

	got := processor.keys()
	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}

	for i := range want {
		if got[i] != want[i] {
			t.Errorf("activity %d: expected %q, got %q", i, want[i], got[i])
		}
	}
}

func TestRun_AsksGitLabOnlyForRecentlyActiveProjects(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()

	_, err := runPass(t, read, conn, &recorder{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	// Without this filter every pass would cost a request per project on
	// the instance, however quiet it was, which is what makes a daily
	// sweep affordable at all.
	if read.projectsOpt.LastActivityAfter == nil {
		t.Fatal("expected the project listing to be narrowed to recently active projects")
	}

	want := startedAt.Add(-testLookback)
	if !read.projectsOpt.LastActivityAfter.Equal(want) {
		t.Errorf("expected projects active since %s, got %s", want, read.projectsOpt.LastActivityAfter)
	}
}

// GitLab's event date filter is day-granular and excludes the date given,
// so a window opening partway through a day has to ask for the day before
// or lose that day's earlier half.
func TestRun_AsksForEventsFromADayBeforeTheWindow(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()

	_, err := runPass(t, read, conn, &recorder{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	after := read.eventsOpt[1].After
	if after == nil {
		t.Fatal("expected an after filter on the event listing")
	}

	want := gitlab.ISOTime(startedAt.Add(-testLookback).AddDate(0, 0, -1))
	if time.Time(*after) != time.Time(want) {
		t.Errorf("expected events after %s, got %s", time.Time(want), time.Time(*after))
	}
}

// A pipeline that started before the window and finished inside it is
// exactly the case a lost delivery costs, so pipelines are selected by
// when they were last updated rather than when they were created.
func TestRun_SelectsPipelinesByUpdateTime(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()

	_, err := runPass(t, read, conn, &recorder{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	opt := read.pipelinesOpt[1]
	if opt.UpdatedAfter == nil {
		t.Fatal("expected pipelines to be filtered on their update time")
	}

	if opt.CreatedAfter != nil {
		t.Error("expected no creation filter, it would miss a pipeline that finished inside the window")
	}

	want := startedAt.Add(-testLookback)
	if !opt.UpdatedAfter.Equal(want) {
		t.Errorf("expected pipelines updated since %s, got %s", want, opt.UpdatedAfter)
	}
}

func TestRun_SkipsProjectsOutsideAGroup(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()
	read.projects = append(read.projects, userProject(2))

	report, err := runPass(t, read, conn, &recorder{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Projects != 1 || report.ProjectsSkipped != 1 {
		t.Errorf("expected the personal-namespace project to be skipped, got %+v", report)
	}
}

func TestRun_SkipsProjectsItCannotRead(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()
	read.projects = append(read.projects, groupProject(2))
	read.eventsErr = map[int64]error{2: statusErr(http.StatusForbidden)}

	report, err := runPass(t, read, conn, &recorder{})
	if err != nil {
		t.Fatalf("expected one unreadable project not to fail the pass, got: %v", err)
	}

	if report.Projects != 1 || report.ProjectsSkipped != 1 {
		t.Errorf("expected the unreadable project to be skipped, got %+v", report)
	}
}

func TestRun_StopsOnAnInstanceWideFailure(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()
	read.eventsErr = map[int64]error{1: statusErr(http.StatusInternalServerError)}

	_, err := runPass(t, read, conn, &recorder{})
	if err == nil {
		t.Fatal("expected a failing instance to fail the pass")
	}
}

// The watermark is what makes a failed pass recoverable: leaving it alone
// means the next pass covers the same window rather than stepping over the
// half that was never read.
func TestRun_LeavesTheWatermarkAloneOnFailure(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()
	read.projectsErr = errors.New("gitlab is down")

	_, err := runPass(t, read, conn, &recorder{})
	if err == nil {
		t.Fatal("expected the pass to fail")
	}

	if _, found, stateErr := CompletedAt(conn); stateErr != nil || found {
		t.Errorf("expected no watermark after a failed pass, found=%v err=%v", found, stateErr)
	}
}

// It records when the pass began, not when it ended: activity that happens
// while a pass runs may have been walked past before it existed, so a
// watermark at the finish line would step over it.
func TestRun_RecordsTheWatermarkAtTheStartOfThePass(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	_, err := runPass(t, oneProjectInstance(), conn, &recorder{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	completedAt, found, err := CompletedAt(conn)
	if err != nil || !found {
		t.Fatalf("expected a watermark, found=%v err=%v", found, err)
	}

	if !completedAt.Equal(startedAt) {
		t.Errorf("expected the watermark at %s, got %s", startedAt, completedAt)
	}
}

func TestRun_ReportsNoGapOnARoutinePass(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	if err := markCompleted(conn, startedAt.Add(-24*time.Hour)); err != nil {
		t.Fatalf("failed to seed the watermark: %v", err)
	}

	report, err := runPass(t, oneProjectInstance(), conn, &recorder{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Gap != 0 {
		t.Errorf("expected no gap when the look-back already covers the last pass, got %s", report.Gap)
	}

	if !report.Since.Equal(startedAt.Add(-testLookback)) {
		t.Errorf("expected the configured look-back, got a window from %s", report.Since)
	}
}

// An app that was down for a week comes back and re-reads the week, rather
// than covering two days and abandoning the other five to a hole nothing
// will revisit.
func TestRun_WidensTheWindowToCoverMissedPasses(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	lastPass := startedAt.Add(-7 * 24 * time.Hour)

	if err := markCompleted(conn, lastPass); err != nil {
		t.Fatalf("failed to seed the watermark: %v", err)
	}

	report, err := runPass(t, oneProjectInstance(), conn, &recorder{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	want := lastPass.Add(-watermarkSlack)
	if !report.Since.Equal(want) {
		t.Errorf("expected the window to reach back to %s, got %s", want, report.Since)
	}

	if report.Gap <= 0 {
		t.Error("expected the missed time to be reported, so it is visible rather than silent")
	}
}

func TestRun_PropagatesProcessorFailures(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	_, err := runPass(t, oneProjectInstance(), conn, &recorder{err: errors.New("database is down")})
	if err == nil {
		t.Fatal("expected a failing processor to fail the pass")
	}

	if _, found, completedErr := CompletedAt(conn); completedErr != nil || found {
		t.Error("expected no watermark after a pass whose activity was never counted")
	}
}
