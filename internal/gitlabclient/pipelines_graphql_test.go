package gitlabclient

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// graphQLRequest is the body of a GraphQL request.
type graphQLRequest struct {
	Variables map[string]any `json:"variables"`
	Query     string         `json:"query"`
}

// graphQLServer answers the n-th GraphQL request with pages[n], recording
// every request. REST requests are answered with a 404.
func graphQLServer(t *testing.T, pages []string, requests *[]graphQLRequest) *ReadClient {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/graphql" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)

			if _, err := w.Write([]byte(`{"message": "404 Project Not Found"}`)); err != nil {
				t.Error(err)
			}

			return
		}

		var request graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("failed to decode request: %v", err)
		}

		*requests = append(*requests, request)

		w.Header().Set("Content-Type", "application/json")

		if _, err := w.Write([]byte(pages[min(len(*requests), len(pages))-1])); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)

	client, err := NewReadClient(server.URL, "token")
	if err != nil {
		t.Fatalf("failed to build client: %v", err)
	}

	return client
}

const (
	firstPipelinesPage = `{"data": {"project": {"pipelines": {
		"pageInfo": {"hasNextPage": true, "endCursor": "c1"},
		"nodes": [{
			"id": "gid://gitlab/Ci::Pipeline/12", "status": "SUCCESS", "ref": "main",
			"createdAt": "2024-05-03T10:00:00Z", "updatedAt": "2024-05-03T10:05:00Z",
			"user": {"id": "gid://gitlab/User/7", "username": "alice", "avatarUrl": "/uploads/-/system/user/avatar/7/a.png"}
		}]
	}}}}`
	lastPipelinesPage = `{"data": {"project": {"pipelines": {
		"pageInfo": {"hasNextPage": false, "endCursor": "c2"},
		"nodes": [
			{"id": "gid://gitlab/Ci::Pipeline/11", "status": "WAITING_FOR_RESOURCE", "ref": "main", "createdAt": "2024-05-03T09:00:00Z", "user": null},
			{"id": "gid://gitlab/Ci::Pipeline/10", "status": "FAILED", "ref": "dev", "createdAt": "2024-05-03T08:00:00Z",
			 "user": {"id": "gid://gitlab/User/8", "username": "bob", "avatarUrl": "https://secure.gravatar.com/avatar/b"}}
		]
	}}}}`
)

func TestListProjectPipelinesWithUser_FollowsCursorsAndMapsFields(t *testing.T) {
	t.Parallel()

	var requests []graphQLRequest

	client := graphQLServer(t, []string{firstPipelinesPage, lastPipelinesPage}, &requests)
	updatedAfter := time.Date(2024, time.May, 1, 0, 0, 0, 0, time.FixedZone("CEST", 2*60*60))

	var got []*gitlab.Pipeline

	for pipeline, err := range client.ListProjectPipelinesWithUser("team/app", 42, &PipelineFilter{UpdatedAfter: &updatedAfter}) {
		if err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}

		got = append(got, pipeline)
	}

	if len(got) != 3 || got[0].ID != 12 || got[1].ID != 11 || got[2].ID != 10 {
		t.Fatalf("expected pipelines 12, 11 and 10, got %+v", got)
	}

	first := got[0]
	if first.ProjectID != 42 || first.Status != "success" || first.Ref != "main" || first.CreatedAt == nil {
		t.Errorf("unexpected first pipeline: %+v", first)
	}

	if first.User == nil || first.User.ID != 7 || first.User.Username != "alice" {
		t.Errorf("expected alice as the first pipeline's user, got %+v", first.User)
	}

	if got[1].User != nil || got[1].Status != "waiting_for_resource" {
		t.Errorf("expected no user and a lowercased status, got %+v", got[1])
	}

	if got[2].User.AvatarURL != "https://secure.gravatar.com/avatar/b" {
		t.Errorf("expected an absolute avatar to be kept, got %q", got[2].User.AvatarURL)
	}

	if len(requests) != 2 {
		t.Fatalf("expected two requests, got %d", len(requests))
	}

	vars := requests[0].Variables
	if vars["fullPath"] != "team/app" || vars["updatedAfter"] != "2024-04-30T22:00:00Z" || vars["after"] != nil {
		t.Errorf("unexpected first page variables: %v", vars)
	}

	if requests[1].Variables["after"] != "c1" {
		t.Errorf("expected the second page to start after c1, got %v", requests[1].Variables)
	}
}

func TestListProjectPipelinesWithUser_ResolvesRelativeAvatarsAgainstTheInstance(t *testing.T) {
	t.Parallel()

	var requests []graphQLRequest

	client := graphQLServer(t, []string{firstPipelinesPage, lastPipelinesPage}, &requests)

	for pipeline, err := range client.ListProjectPipelinesWithUser("team/app", 42, nil) {
		if err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}

		base := client.raw.BaseURL()
		want := base.Scheme + "://" + base.Host + "/uploads/-/system/user/avatar/7/a.png"

		if pipeline.User.AvatarURL != want {
			t.Errorf("expected %q, got %q", want, pipeline.User.AvatarURL)
		}

		break
	}

	if _, ok := requests[0].Variables["updatedAfter"]; ok {
		t.Errorf("expected no updatedAfter without a filter, got %v", requests[0].Variables)
	}
}

func TestListProjectPipelinesWithUser_ReportsAnInvisibleProjectAsNotFound(t *testing.T) {
	t.Parallel()

	var requests []graphQLRequest

	client := graphQLServer(t, []string{`{"data": {"project": null}}`}, &requests)

	for _, err := range client.ListProjectPipelinesWithUser("team/gone", 1, nil) {
		if !IsNotFound(err) {
			t.Errorf("expected a not-found error, got: %v", err)
		}
	}
}

func TestListProjectPipelinesWithUser_FollowsAProjectMovedSinceItWasListed(t *testing.T) {
	t.Parallel()

	var paths []string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/api/v4/projects/1" {
			if _, err := w.Write([]byte(`{"id": 1, "path_with_namespace": "team/renamed"}`)); err != nil {
				t.Error(err)
			}

			return
		}

		var request graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("failed to decode request: %v", err)
		}

		path := request.Variables["fullPath"]
		paths = append(paths, fmt.Sprint(path))

		body := `{"data": {"project": null}}`
		if path == "team/renamed" {
			body = lastPipelinesPage
		}

		if _, err := w.Write([]byte(body)); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)

	client, err := NewReadClient(server.URL, "token")
	if err != nil {
		t.Fatalf("failed to build client: %v", err)
	}

	count := 0

	for _, err := range client.ListProjectPipelinesWithUser("team/app", 1, nil) {
		if err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}

		count++
	}

	if count != 2 || len(paths) != 2 || paths[1] != "team/renamed" {
		t.Errorf("expected the pipelines at the project's new path, got %d pipelines from %v", count, paths)
	}
}

func TestListProjectPipelinesWithUser_ReportsGraphQLErrors(t *testing.T) {
	t.Parallel()

	var requests []graphQLRequest

	client := graphQLServer(t, []string{`{"data": null, "errors": [{"message": "Field 'pipelines' is broken"}]}`}, &requests)

	var got error

	for _, err := range client.ListProjectPipelinesWithUser("team/app", 1, nil) {
		got = err
	}

	if got == nil || IsNotFound(got) {
		t.Errorf("expected the GraphQL error, got: %v", got)
	}
}

func TestListProjectPipelinesWithUser_RejectsMalformedGlobalIDs(t *testing.T) {
	t.Parallel()

	var requests []graphQLRequest

	client := graphQLServer(t, []string{`{"data": {"project": {"pipelines": {
		"pageInfo": {"hasNextPage": false},
		"nodes": [{"id": "gid://gitlab/Ci::Pipeline/abc", "status": "SUCCESS"}]
	}}}}`}, &requests)

	var got error

	for _, err := range client.ListProjectPipelinesWithUser("team/app", 1, nil) {
		got = err
	}

	if got == nil {
		t.Error("expected an error for a non-numeric global ID")
	}
}

func TestListProjectPipelinesWithUser_StopsWhenTheCallerDoes(t *testing.T) {
	t.Parallel()

	var requests []graphQLRequest

	client := graphQLServer(t, []string{firstPipelinesPage, lastPipelinesPage}, &requests)

	for _, err := range client.ListProjectPipelinesWithUser("team/app", 1, nil) {
		if err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}

		break
	}

	if len(requests) != 1 {
		t.Errorf("expected one request, got %d", len(requests))
	}
}
