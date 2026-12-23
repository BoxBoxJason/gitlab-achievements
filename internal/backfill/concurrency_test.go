package backfill

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// pushOn builds a push event on a project.
func pushOn(projectID, eventID int64) *gitlab.ProjectEvent {
	return &gitlab.ProjectEvent{
		ID: eventID, AuthorID: 10, AuthorUsername: "alice", ProjectID: projectID,
		ActionName: "pushed to", CreatedAt: "2024-05-03T10:00:00Z",
		PushData: gitlab.ProjectEventPushData{Action: "pushed", RefType: "branch", CommitCount: 1},
	}
}

// pushOnEach builds an instance with one push on each of the projects.
func pushOnEach(projectIDs ...int64) *fakeReader {
	reader := &fakeReader{events: map[int64][]*gitlab.ProjectEvent{}}

	for _, projectID := range projectIDs {
		reader.projects = append(reader.projects, groupProject(projectID))
		reader.events[projectID] = []*gitlab.ProjectEvent{pushOn(projectID, projectID*100)}
	}

	return reader
}

// barrier holds every activity until want projects have one in progress.
type barrier struct {
	arrived map[int64]bool
	release chan struct{}
	want    int
	mu      sync.Mutex
}

func (b *barrier) Process(ctx context.Context, event *activity.Event) error {
	b.mu.Lock()
	b.arrived[event.ProjectID] = true

	if len(b.arrived) == b.want {
		select {
		case <-b.release:
		default:
			close(b.release)
		}
	}
	b.mu.Unlock()

	select {
	case <-b.release:
		return nil
	case <-time.After(5 * time.Second):
		return errors.New("projects were not walked at the same time")
	case <-ctx.Done():
		return fmt.Errorf("walk canceled: %w", ctx.Err())
	}
}

func TestRun_WalksProjectsAtTheSameTime(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	processor := &barrier{arrived: map[int64]bool{}, release: make(chan struct{}), want: 3}

	report, err := Run(context.Background(), pushOnEach(1, 2, 3), conn, processor, &Options{Concurrency: 3})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.Projects != 3 || report.Events != 3 {
		t.Errorf("expected 3 projects and 3 events, got %+v", report)
	}
}

func TestRun_PersistsEveryProjectStillInFlight(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	reader := pushOnEach(1, 2, 3)
	reader.eventsErr = map[int64]error{1: statusErr(500)}

	run := newRunner(reader, conn, &recorder{}, &Options{}, &progress{})

	for _, project := range reader.projects {
		if _, walk := run.list(project); !walk {
			t.Fatalf("expected project %d to be walked", project.ID)
		}
	}

	if err := run.finish(3, countWalked); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if err := run.checkpoint(2, projectCursor{Phase: phasePipelines, LastPipelineID: 7}, 0, nil); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if err := run.flush(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	saved, err := loadProgress(conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	want := progress{
		InFlight: map[int64]projectCursor{
			1: {Phase: phaseEvents},
			2: {Phase: phasePipelines, LastPipelineID: 7},
		},
		ListedUpTo: 3,
	}
	if !reflect.DeepEqual(saved, want) {
		t.Errorf("expected %+v, got %+v", want, saved)
	}
}

func TestRun_AdvancesTheWatermarkPastEveryFinishedProject(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	reader := pushOnEach(1, 2, 3)
	reader.projects = append(reader.projects, userProject(4))

	run := newRunner(reader, conn, &recorder{}, &Options{}, &progress{})

	for _, project := range reader.projects {
		run.list(project)
	}

	for _, projectID := range []int64{2, 1} {
		if err := run.finish(projectID, countWalked); err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
	}

	saved, err := loadProgress(conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	want := progress{InFlight: map[int64]projectCursor{3: {Phase: phaseEvents}}, LastProjectID: 2, ListedUpTo: 4}
	if !reflect.DeepEqual(saved, want) {
		t.Errorf("expected %+v, got %+v", want, saved)
	}

	if err = run.finish(3, countWalked); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if saved, err = loadProgress(conn); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if !reflect.DeepEqual(saved, progress{LastProjectID: 4, ListedUpTo: 4}) {
		t.Errorf("expected the watermark past the skipped personal project, got %+v", saved)
	}
}

func TestRun_ResumesEachInFlightProjectAndSkipsFinishedOnes(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	reader := pushOnEach(1, 2, 3, 4)
	reader.events[1] = append(reader.events[1], &gitlab.ProjectEvent{
		ID: 101, AuthorID: 10, AuthorUsername: "alice", ProjectID: 1,
		ActionName: "pushed to", CreatedAt: "2024-05-04T10:00:00Z",
		PushData: gitlab.ProjectEventPushData{Action: "pushed", RefType: "branch", CommitCount: 1},
	})

	seeded := progress{
		InFlight: map[int64]projectCursor{
			2: {Phase: phaseEvents, EventsCursor: "2024-05-04"},
			3: {Phase: phaseMergeRequests},
		},
		LastProjectID: 1,
		ListedUpTo:    4,
	}
	if err := saveProgress(conn, &seeded); err != nil {
		t.Fatalf("failed to seed progress: %v", err)
	}

	report, err := Run(context.Background(), reader, conn, &recorder{}, &Options{Concurrency: 2})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if !report.Resumed || report.Projects != 2 {
		t.Errorf("expected the two in-flight projects to be resumed, got %+v", report)
	}

	if *reader.projectsOpt.IDAfter != 1 {
		t.Errorf("expected the listing to resume after the watermark, got %d", *reader.projectsOpt.IDAfter)
	}

	if _, listed := reader.eventsOpt[2]; !listed {
		t.Error("expected project 2's events to be walked again from its cursor")
	} else if after := reader.eventsOpt[2].After; after == nil || time.Time(*after).Format(time.DateOnly) != "2024-05-03" {
		t.Errorf("expected project 2's events to resume from its cursor, got %v", after)
	}

	for _, projectID := range []int64{1, 3, 4} {
		if _, listed := reader.eventsOpt[projectID]; listed {
			t.Errorf("expected project %d's events not to be walked again", projectID)
		}
	}

	if _, listed := reader.mergedOpt[3]; !listed {
		t.Error("expected project 3 to resume at its merge requests")
	}
}

// flaky fails each activity's first attempt.
type flaky struct {
	seen  map[string]bool
	inner recorder
	mu    sync.Mutex
}

func (f *flaky) Process(ctx context.Context, event *activity.Event) error {
	f.mu.Lock()
	first := !f.seen[event.DedupKey]
	f.seen[event.DedupKey] = true
	f.mu.Unlock()

	if first {
		return errors.New("database is locked")
	}

	return f.inner.Process(ctx, event)
}

func TestRun_RetriesAnActivityTheProcessorFailed(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	processor := &flaky{seen: map[string]bool{}}

	report, err := Run(context.Background(), pushOnEach(1, 2), conn, processor, &Options{Concurrency: 2})
	if err != nil {
		t.Fatalf("expected the retry to recover, got: %v", err)
	}

	if report.Events != 2 || len(processor.inner.events) != 2 {
		t.Errorf("expected both pushes processed once, got %+v and %d activities", report, len(processor.inner.events))
	}
}

func TestRun_StopsOnAnActivityThatKeepsFailing(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	_, err := Run(context.Background(), pushOnEach(1, 2), conn, &recorder{err: errors.New("broken")}, &Options{Concurrency: 2})
	if err == nil {
		t.Fatal("expected the walk to stop, got nil")
	}

	saved, loadErr := loadProgress(conn)
	if loadErr != nil {
		t.Fatalf("expected no error, got: %v", loadErr)
	}

	if saved.LastProjectID != 0 || len(saved.InFlight) == 0 {
		t.Errorf("expected the failed projects to stay in flight, got %+v", saved)
	}
}
