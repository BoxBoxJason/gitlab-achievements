package reconcile

import (
	"context"
	"iter"
	"net/http"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"gorm.io/gorm"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
)

// startedAt is the fixed "now" every pass in these tests runs at, so the
// windows they ask GitLab for are assertable.
var startedAt = time.Date(2026, time.March, 4, 12, 0, 0, 0, time.UTC)

func testConn(t *testing.T) *gorm.DB {
	t.Helper()

	conn, err := appdb.Open("sqlite://:memory:")
	if err != nil {
		t.Fatalf("failed to open in-memory test database: %v", err)
	}

	if err = appdb.Migrate(conn); err != nil {
		t.Fatalf("failed to migrate test database: %v", err)
	}

	return conn
}

func groupProject(id int64) *gitlab.Project {
	return &gitlab.Project{
		ID:        id,
		Namespace: &gitlab.ProjectNamespace{ID: 100 + id, Kind: "group"},
	}
}

func userProject(id int64) *gitlab.Project {
	return &gitlab.Project{
		ID:        id,
		Namespace: &gitlab.ProjectNamespace{ID: 100 + id, Kind: "user"},
	}
}

// fakeReader serves a canned instance to a pass and records what it was
// asked for, so tests can assert on the window requested as well as on the
// activity produced.
type fakeReader struct {
	projectsOpt  gitlab.ListProjectsOptions
	projectsErr  error
	previous     map[int64]gitlab.BuildStateValue
	details      map[int64]*gitlab.Pipeline
	merged       map[int64][]*gitlab.BasicMergeRequest
	releases     map[int64][]*gitlab.Release
	pipelines    map[int64][]*gitlab.PipelineInfo
	eventsErr    map[int64]error
	pipelinesErr map[int64]error
	events       map[int64][]*gitlab.ProjectEvent
	eventsOpt    map[int64]gitlab.ListProjectVisibleEventsOptions
	pipelinesOpt map[int64]gitlab.ListProjectPipelinesOptions
	mergedOpt    map[int64]gitlab.ListProjectMergeRequestsOptions
	projects     []*gitlab.Project
	lookups      []int64
}

func (f *fakeReader) ListProjects(opt *gitlab.ListProjectsOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Project, error] {
	f.projectsOpt = *opt

	return func(yield func(*gitlab.Project, error) bool) {
		if f.projectsErr != nil {
			yield(nil, f.projectsErr)

			return
		}

		for _, project := range f.projects {
			if !yield(project, nil) {
				return
			}
		}
	}
}

func (f *fakeReader) ListProjectVisibleEvents(pid any, opt *gitlab.ListProjectVisibleEventsOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.ProjectEvent, error] {
	projectID := asInt64(pid)

	if f.eventsOpt == nil {
		f.eventsOpt = map[int64]gitlab.ListProjectVisibleEventsOptions{}
	}

	f.eventsOpt[projectID] = *opt

	return func(yield func(*gitlab.ProjectEvent, error) bool) {
		if err := f.eventsErr[projectID]; err != nil {
			yield(nil, err)

			return
		}

		for _, event := range f.events[projectID] {
			if !yield(event, nil) {
				return
			}
		}
	}
}

func (f *fakeReader) ListProjectPipelines(pid any, opt *gitlab.ListProjectPipelinesOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.PipelineInfo, error] {
	projectID := asInt64(pid)

	if f.pipelinesOpt == nil {
		f.pipelinesOpt = map[int64]gitlab.ListProjectPipelinesOptions{}
	}

	f.pipelinesOpt[projectID] = *opt

	return func(yield func(*gitlab.PipelineInfo, error) bool) {
		if err := f.pipelinesErr[projectID]; err != nil {
			yield(nil, err)

			return
		}

		for _, info := range f.pipelines[projectID] {
			if !yield(info, nil) {
				return
			}
		}
	}
}

func (f *fakeReader) GetPipeline(_ any, pipeline int64, _ ...gitlab.RequestOptionFunc) (*gitlab.Pipeline, error) {
	found, ok := f.details[pipeline]
	if !ok {
		return nil, gitlab.ErrNotFound
	}

	return found, nil
}

func (f *fakeReader) ListProjectMergeRequests(pid any, opt *gitlab.ListProjectMergeRequestsOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.BasicMergeRequest, error] {
	projectID := asInt64(pid)

	if f.mergedOpt == nil {
		f.mergedOpt = map[int64]gitlab.ListProjectMergeRequestsOptions{}
	}

	f.mergedOpt[projectID] = *opt

	return func(yield func(*gitlab.BasicMergeRequest, error) bool) {
		for _, mr := range f.merged[projectID] {
			if !yield(mr, nil) {
				return
			}
		}
	}
}

func (f *fakeReader) ListReleases(pid any, _ *gitlab.ListReleasesOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Release, error] {
	projectID := asInt64(pid)

	return func(yield func(*gitlab.Release, error) bool) {
		for _, release := range f.releases[projectID] {
			if !yield(release, nil) {
				return
			}
		}
	}
}

func (f *fakeReader) LastPipelineOutcome(_ any, _ string, beforeID int64, _ ...gitlab.RequestOptionFunc) (gitlab.BuildStateValue, error) {
	f.lookups = append(f.lookups, beforeID)

	return f.previous[beforeID], nil
}

// recorder collects everything a pass hands to the achievement engine.
type recorder struct {
	err    error
	events []activity.Event
}

func (r *recorder) Process(_ context.Context, event *activity.Event) error {
	if r.err != nil {
		return r.err
	}

	r.events = append(r.events, *event)

	return nil
}

func (r *recorder) keys() []string {
	keys := make([]string, 0, len(r.events))
	for _, event := range r.events {
		keys = append(keys, event.DedupKey)
	}

	return keys
}

func statusErr(code int) error {
	return &gitlab.ErrorResponse{StatusCode: code, Message: http.StatusText(code)}
}

// oneProjectInstance is a minimal instance: one group project with a push
// and a successful pipeline in the window.
func oneProjectInstance() *fakeReader {
	createdAt := startedAt.Add(-time.Hour)

	return &fakeReader{
		projects: []*gitlab.Project{groupProject(1)},
		events: map[int64][]*gitlab.ProjectEvent{
			1: {{
				ID: 100, AuthorID: 10, AuthorUsername: "alice", ProjectID: 1,
				ActionName: "pushed to", CreatedAt: createdAt.Format(time.RFC3339),
				PushData: gitlab.ProjectEventPushData{
					Action: "pushed", RefType: "branch", Ref: "main",
					CommitTo: "abc", CommitCount: 3,
				},
			}},
		},
		pipelines: map[int64][]*gitlab.PipelineInfo{
			1: {{ID: 500}},
		},
		details: map[int64]*gitlab.Pipeline{
			500: {
				ID: 500, ProjectID: 1, Status: "success", CreatedAt: &createdAt,
				User: &gitlab.BasicUser{ID: 10, Username: "alice"},
			},
		},
	}
}

func runPass(t *testing.T, read activityReader, conn *gorm.DB, processor activity.Processor) (*Report, error) {
	t.Helper()

	return Run(t.Context(), read, conn, processor, Options{
		Lookback: testLookback,
		Now:      func() time.Time { return startedAt },
		Commits:  authoredAll{},
	})
}

// asInt64 returns id when it is an int64, and 0 otherwise.
func asInt64(id any) int64 {
	if value, ok := id.(int64); ok {
		return value
	}

	return 0
}

// authoredAll credits every commit of a push to its pusher.
type authoredAll struct{}

func (authoredAll) Authored(_ context.Context, push *eventsapi.Push) (int64, error) {
	return push.Total, nil
}
