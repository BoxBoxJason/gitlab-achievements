package backfill

import (
	"context"
	"iter"
	"net/http"
	"slices"
	"sync"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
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
	previous        map[int64]gitlab.BuildStateValue
	projectsOpt     gitlab.ListProjectsOptions
	projectsErr     error
	eventsOpt       map[int64]gitlab.ListProjectVisibleEventsOptions
	releases        map[int64][]*gitlab.Release
	eventsErr       map[int64]error
	pipelinesErr    map[int64]error
	merged          map[int64][]*gitlab.BasicMergeRequest
	pipelinesFilter map[int64]gitlabclient.PipelineFilter
	pipelinesPath   map[int64]string
	mergedOpt       map[int64]gitlab.ListProjectMergeRequestsOptions
	// pipelines are listed newest first, as GraphQL does; fixtures hold
	// them oldest first.
	pipelines map[int64][]*gitlab.Pipeline
	events    map[int64][]*gitlab.ProjectEvent
	projects  []*gitlab.Project
	// mu guards the recorded requests, which concurrent walks write.
	mu sync.Mutex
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

	f.mu.Lock()
	defer f.mu.Unlock()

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

func (f *fakeReader) ListProjectPipelinesWithUser(fullPath string, projectID int64, filter *gitlabclient.PipelineFilter, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Pipeline, error] {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.pipelinesFilter == nil {
		f.pipelinesFilter = map[int64]gitlabclient.PipelineFilter{}
		f.pipelinesPath = map[int64]string{}
	}

	f.pipelinesFilter[projectID] = *filter
	f.pipelinesPath[projectID] = fullPath

	return func(yield func(*gitlab.Pipeline, error) bool) {
		if err := f.pipelinesErr[projectID]; err != nil {
			yield(nil, err)

			return
		}

		for _, pipeline := range slices.Backward(f.pipelines[projectID]) {
			if !yield(pipeline, nil) {
				return
			}
		}
	}
}

func (f *fakeReader) ListProjectMergeRequests(pid any, opt *gitlab.ListProjectMergeRequestsOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.BasicMergeRequest, error] {
	projectID := asInt64(pid)

	f.mu.Lock()
	defer f.mu.Unlock()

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
	mu     sync.Mutex
}

func (r *recorder) Process(_ context.Context, event *activity.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()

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
// LastPipelineOutcomes answers from previous, keyed by the pipeline asked
// about.
func (f *fakeReader) LastPipelineOutcomes(_ any, _ string, beforeIDs []int64, _ ...gitlab.RequestOptionFunc) (map[int64]gitlab.BuildStateValue, error) {
	outcomes := map[int64]gitlab.BuildStateValue{}

	for _, id := range beforeIDs {
		if status, known := f.previous[id]; known {
			outcomes[id] = status
		}
	}

	return outcomes, nil
}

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
		pipelines: map[int64][]*gitlab.Pipeline{
			1: {{ID: 500, ProjectID: 1, Status: "success", CreatedAt: &createdAt, User: &gitlab.BasicUser{ID: 10, Username: "alice"}}},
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
