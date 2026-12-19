package webhook

import (
	"errors"
	"iter"
	"net/http"
	"strings"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
)

// fakeEvents serves canned events then an optional error, and records what
// it was asked and how many events were read.
type fakeEvents struct {
	err    error
	opt    *gitlab.ListProjectVisibleEventsOptions
	events []*gitlab.ProjectEvent
	asked  []any
	read   int
}

func (f *fakeEvents) ListProjectVisibleEvents(pid any, opt *gitlab.ListProjectVisibleEventsOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.ProjectEvent, error] {
	f.asked = append(f.asked, pid)
	f.opt = opt

	return func(yield func(*gitlab.ProjectEvent, error) bool) {
		for _, event := range f.events {
			f.read++

			if !yield(event, nil) {
				return
			}
		}

		if f.err != nil {
			yield(nil, f.err)
		}
	}
}

func milestoneClosedBy(userID, milestoneID int64) *gitlab.ProjectEvent {
	return &gitlab.ProjectEvent{
		ID: 900 + userID, ProjectID: 7, AuthorID: userID, AuthorUsername: "alice",
		TargetType: "Milestone", TargetID: milestoneID, ActionName: "closed", CreatedAt: "2026-03-04T11:59:00Z",
	}
}

const milestoneClosedHook = `{
  "object_kind": "milestone",
  "event_type": "milestone",
  "action": "close",
  "project": {"id": 7},
  "group": null,
  "object_attributes": {"id": 61, "iid": 3, "title": "v1", "state": "closed", "group_id": null, "project_id": 7}
}`

func TestReceiver_AClosedMilestoneIsCreditedToItsLatestCloser(t *testing.T) {
	t.Parallel()

	queue := &fakeDispatcher{}
	source := &fakeEvents{events: []*gitlab.ProjectEvent{
		milestoneClosedBy(20, 60), milestoneClosedBy(10, 61), milestoneClosedBy(30, 61),
	}}

	deliver(t, NewReceiver("s3cr3t", queue, WithEvents(source)), "s3cr3t", "Milestone Hook", milestoneClosedHook)

	events := queue.accepted()
	if len(events) != 1 || events[0].Kind != activity.KindMilestoneClosed || events[0].ActorID != 10 {
		t.Fatalf("expected the milestone credited to user 10, got %+v", events)
	}

	if len(source.asked) != 1 || source.asked[0] != int64(7) || source.read != 2 {
		t.Errorf("expected one listing of project 7 read up to the match, got %v and %d events", source.asked, source.read)
	}

	if *source.opt.Sort != "desc" || *source.opt.Action != gitlab.ClosedEventType || *source.opt.TargetType != gitlab.MilestoneEventTargetType {
		t.Errorf("expected closed milestones newest first, got %+v", source.opt)
	}
}

func TestDedupKeysAgree_MilestoneClosed(t *testing.T) {
	t.Parallel()

	queue := &fakeDispatcher{}
	source := &fakeEvents{events: []*gitlab.ProjectEvent{milestoneClosedBy(10, 61)}}

	deliver(t, NewReceiver("s3cr3t", queue, WithEvents(source)), "s3cr3t", "Milestone Hook", milestoneClosedHook)

	agreesOn(t, activity.KindMilestoneClosed, queue.accepted(), eventsapi.NormalizeProjectEvent(milestoneClosedBy(30, 61)))
}

func TestReceiver_OnlyAClosedProjectMilestoneCostsALookup(t *testing.T) {
	t.Parallel()

	queue := &fakeDispatcher{}
	source := &fakeEvents{events: []*gitlab.ProjectEvent{milestoneClosedBy(10, 61)}}
	receiver := NewReceiver("s3cr3t", queue, WithEvents(source))

	for _, action := range []string{"create", "reopen", "delete"} {
		deliver(t, receiver, "s3cr3t", "Milestone Hook", strings.Replace(milestoneClosedHook, `"close"`, `"`+action+`"`, 1))
	}

	deliver(t, receiver, "s3cr3t", "Milestone Hook", strings.Replace(milestoneClosedHook, `"project": {"id": 7}`, `"project": null`, 1))

	if len(source.asked) != 0 || len(queue.accepted()) != 0 {
		t.Errorf("expected nothing looked up or counted, got %v and %+v", source.asked, queue.accepted())
	}
}

func TestReceiver_AMilestoneWhoseCloserIsUnknownStillAnswers200(t *testing.T) {
	t.Parallel()

	sources := map[string]*fakeEvents{
		"read failure":  {err: errors.New("boom")},
		"no such event": {events: []*gitlab.ProjectEvent{milestoneClosedBy(10, 60)}},
	}

	for name, source := range sources {
		queue := &fakeDispatcher{}
		resp := deliver(t, NewReceiver("s3cr3t", queue, WithEvents(source)), "s3cr3t", "Milestone Hook", milestoneClosedHook)

		if resp.Code != http.StatusOK || len(queue.accepted()) != 0 {
			t.Errorf("%s: expected a quiet 200 with nothing queued, got %d and %+v", name, resp.Code, queue.accepted())
		}
	}
}
