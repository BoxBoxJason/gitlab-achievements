package backfill

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

// batchRecorder records the batches it is handed, failing them all when
// batchErr is set.
type batchRecorder struct {
	*recorder

	batchErr error
	batches  []int
}

func (r *batchRecorder) ProcessBatch(ctx context.Context, events []activity.Event) error {
	r.batches = append(r.batches, len(events))

	if r.batchErr != nil {
		return r.batchErr
	}

	for i := range events {
		err := r.Process(ctx, &events[i])
		if err != nil {
			return err
		}
	}

	return nil
}

// pushes builds a reader of one project with count pushes, one a day.
func pushes(count int) *fakeReader {
	reader := &fakeReader{projects: []*gitlab.Project{groupProject(1)}, events: map[int64][]*gitlab.ProjectEvent{}}

	for i := range count {
		reader.events[1] = append(reader.events[1], &gitlab.ProjectEvent{
			ID: int64(i), AuthorID: 10, ProjectID: 1, ActionName: "pushed to",
			CreatedAt: fmt.Sprintf("2024-%02d-%02dT10:00:00Z", 1+i/28, 1+i%28),
			PushData:  gitlab.ProjectEventPushData{Action: "pushed", RefType: "branch", Ref: "main", CommitTo: fmt.Sprintf("sha%d", i)},
		})
	}

	return reader
}

func TestRun_ProcessesActivityInBatches(t *testing.T) {
	t.Parallel()

	processor := &batchRecorder{recorder: &recorder{}}

	report, err := Run(t.Context(), pushes(batchSize*2+5), testConn(t), processor, &Options{})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(processor.batches) != 3 || processor.batches[0] != batchSize || processor.batches[2] != 5 {
		t.Errorf("expected two full batches and the remaining 5 activities, got %v", processor.batches)
	}

	if want := batchSize*2 + 5; report.Events != want || len(processor.events) != want {
		t.Errorf("expected %d events counted and processed, got %d and %d", want, report.Events, len(processor.events))
	}
}

func TestRun_ProcessesAFailedBatchOneByOne(t *testing.T) {
	t.Parallel()

	processor := &batchRecorder{recorder: &recorder{}, batchErr: errors.New("deadlock detected")}

	report, err := Run(t.Context(), pushes(5), testConn(t), processor, &Options{})
	if err != nil {
		t.Fatalf("expected the activities to be processed one by one, got: %v", err)
	}

	if report.Events != 5 || len(processor.events) != 5 {
		t.Errorf("expected 5 events counted and processed, got %d and %d", report.Events, len(processor.events))
	}
}

// failingReader fails a project's event listing after its last event.
type failingReader struct {
	*fakeReader

	err error
}

func (r failingReader) ListProjectVisibleEvents(pid any, opt *gitlab.ListProjectVisibleEventsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.ProjectEvent, error] {
	return func(yield func(*gitlab.ProjectEvent, error) bool) {
		for event, err := range r.fakeReader.ListProjectVisibleEvents(pid, opt, options...) {
			if !yield(event, err) {
				return
			}
		}

		yield(nil, r.err)
	}
}

func TestRun_KeepsWhatItReadBeforeAListingFails(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	processor := &batchRecorder{recorder: &recorder{}}

	_, err := Run(t.Context(), failingReader{fakeReader: pushes(5), err: statusErr(500)}, conn, processor, &Options{})
	if err == nil {
		t.Fatal("expected the walk to stop, got nil")
	}

	saved, err := loadProgress(conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if len(processor.events) != 5 || saved.InFlight[1].EventsCursor != "2024-01-05" {
		t.Errorf("expected 5 activities and the cursor on the last one's day, got %d and %+v", len(processor.events), saved.InFlight[1])
	}
}

func TestRun_KeepsTheCursorBehindABatchThatFailed(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	processor := &batchRecorder{recorder: &recorder{err: errors.New("database is gone")}}

	_, err := Run(t.Context(), pushes(5), conn, processor, &Options{})
	if err == nil {
		t.Fatal("expected the walk to stop, got nil")
	}

	saved, err := loadProgress(conn)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if cursor := saved.InFlight[1].EventsCursor; cursor != "" {
		t.Errorf("expected no cursor past unprocessed events, got %q", cursor)
	}
}
