package backfill

import (
	"context"
	"iter"
	"net/http"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
)

// groupProject builds a project the walk covers: one owned by a group.
// Projects in personal namespaces are deliberately out of scope (see
// ownedByGroup), so every fixture that expects to be walked needs one.
func groupProject(id int64) *gitlab.Project {
	return &gitlab.Project{
		ID:        id,
		Namespace: &gitlab.ProjectNamespace{ID: 100 + id, Kind: "group"},
	}
}

// userProject builds a project in a personal namespace, which the walk
// skips.
func userProject(id int64) *gitlab.Project {
	return &gitlab.Project{
		ID:        id,
		Namespace: &gitlab.ProjectNamespace{ID: 100 + id, Kind: "user"},
	}
}

// fakeReader serves a canned instance to the walk and records what it was
// asked for, so tests can assert on the request shape (resume cursors,
// look-back filters) as well as on the activity produced.
type fakeReader struct {
	projects  []*gitlab.Project
	events    map[int64][]*gitlab.ProjectEvent
	pipelines map[int64][]*gitlab.PipelineInfo
	details   map[int64]*gitlab.Pipeline
	merged    map[int64][]*gitlab.BasicMergeRequest
	releases  map[int64][]*gitlab.Release

	projectsErr  error
	eventsErr    map[int64]error
	pipelinesErr map[int64]error

	projectsOpt   gitlab.ListProjectsOptions
	eventsOpt     map[int64]gitlab.ListProjectVisibleEventsOptions
	pipelinesOpt  map[int64]gitlab.ListProjectPipelinesOptions
	mergedOpt     map[int64]gitlab.ListProjectMergeRequestsOptions
	detailFetches []int64
}

func (f *fakeReader) ListProjects(opt *gitlab.ListProjectsOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Project, error] {
	f.projectsOpt = *opt

	return func(yield func(*gitlab.Project, error) bool) {
		if f.projectsErr != nil {
			yield(nil, f.projectsErr)

			return
		}

		for _, project := range f.projects {
			if opt.IDAfter != nil && project.ID <= *opt.IDAfter {
				continue
			}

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
	f.detailFetches = append(f.detailFetches, pipeline)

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

// recorder collects everything the walk hands to the achievement engine.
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

func (r *recorder) kinds() []activity.Kind {
	kinds := make([]activity.Kind, 0, len(r.events))
	for _, event := range r.events {
		kinds = append(kinds, event.Kind)
	}

	return kinds
}

func statusErr(code int) error {
	return &gitlab.ErrorResponse{StatusCode: code, Message: http.StatusText(code)}
}

// oneProjectInstance is a minimal instance: one project with one push and
// one successful pipeline.
func oneProjectInstance() *fakeReader {
	createdAt := time.Date(2024, time.May, 3, 10, 0, 0, 0, time.UTC)

	return &fakeReader{
		projects: []*gitlab.Project{groupProject(1)},
		events: map[int64][]*gitlab.ProjectEvent{
			1: {{
				ID: 100, AuthorID: 10, AuthorUsername: "alice", ProjectID: 1,
				ActionName: "pushed to", CreatedAt: "2024-05-03T10:00:00Z",
				PushData: gitlab.ProjectEventPushData{Action: "pushed", RefType: "branch", CommitCount: 3},
			}},
		},
		pipelines: map[int64][]*gitlab.PipelineInfo{1: {{ID: 500, ProjectID: 1}}},
		details: map[int64]*gitlab.Pipeline{
			500: {ID: 500, ProjectID: 1, Status: "success", CreatedAt: &createdAt, User: &gitlab.BasicUser{ID: 10, Username: "alice"}},
		},
	}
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
