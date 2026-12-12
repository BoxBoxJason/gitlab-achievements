package gitlabclient

import (
	"fmt"
	"iter"
	"net/url"
	"strconv"
	"strings"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// projectPipelinesQuery lists a project's pipelines with their triggering
// user, newest first.
const projectPipelinesQuery = `query ProjectPipelines($fullPath: ID!, $first: Int!, $after: String, $updatedAfter: Time) {
  project(fullPath: $fullPath) {
    pipelines(first: $first, after: $after, updatedAfter: $updatedAfter) {
      pageInfo { hasNextPage endCursor }
      nodes { id status ref createdAt updatedAt user { id username avatarUrl } }
    }
  }
}`

// PipelineFilter narrows ListProjectPipelinesWithUser.
type PipelineFilter struct {
	// UpdatedAfter keeps pipelines updated after it. Nil keeps every
	// pipeline.
	UpdatedAfter *time.Time
}

// graphQLError is one entry of a GraphQL response's top-level errors.
type graphQLError struct {
	Message string `json:"message"`
}

// projectPipelinesResponse is the payload of projectPipelinesQuery.
type projectPipelinesResponse struct {
	Data   projectPipelinesData `json:"data"`
	Errors []graphQLError       `json:"errors"`
}

// projectPipelinesData is the data of projectPipelinesQuery.
type projectPipelinesData struct {
	Project *pipelinesProject `json:"project"`
}

// pipelinesProject is the project of projectPipelinesQuery.
type pipelinesProject struct {
	Pipelines pipelineConnection `json:"pipelines"`
}

// pipelineConnection is one page of pipelines.
type pipelineConnection struct {
	PageInfo pageInfo       `json:"pageInfo"`
	Nodes    []pipelineNode `json:"nodes"`
}

// pageInfo is a GraphQL connection's cursor state.
type pageInfo struct {
	EndCursor   string `json:"endCursor"`
	HasNextPage bool   `json:"hasNextPage"`
}

// pipelineNode is one pipeline of projectPipelinesQuery.
type pipelineNode struct {
	CreatedAt *time.Time    `json:"createdAt"`
	UpdatedAt *time.Time    `json:"updatedAt"`
	User      *pipelineUser `json:"user"`
	ID        string        `json:"id"`
	Status    string        `json:"status"`
	Ref       string        `json:"ref"`
}

// pipelineUser is the user who triggered a pipeline.
type pipelineUser struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	AvatarURL string `json:"avatarUrl"`
}

// ListProjectPipelinesWithUser iterates the pipelines of the project at
// fullPath, newest first, with their triggering user, through GraphQL.
// Each pipeline's ProjectID is set to projectID. A project no longer at
// fullPath is looked up again by projectID. A project the token cannot see
// yields an error matching gitlab.ErrNotFound.
func (c *ReadClient) ListProjectPipelinesWithUser(fullPath string, projectID int64, filter *PipelineFilter, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Pipeline, error] {
	return func(yield func(*gitlab.Pipeline, error) bool) {
		path := fullPath

		variables := map[string]any{"fullPath": path, "first": maxPerPage}
		if filter != nil && filter.UpdatedAfter != nil {
			variables["updatedAfter"] = filter.UpdatedAfter.UTC().Format(time.RFC3339)
		}

		for {
			connection, err := c.relocatingPage(projectID, &path, variables, options)
			if err != nil {
				yield(nil, err)

				return
			}

			for i := range connection.Nodes {
				pipeline, convErr := c.convertPipeline(&connection.Nodes[i], projectID)
				if !yield(pipeline, convErr) || convErr != nil {
					return
				}
			}

			if !connection.PageInfo.HasNextPage || connection.PageInfo.EndCursor == "" {
				return
			}

			variables["after"] = connection.PageInfo.EndCursor
		}
	}
}

// relocatingPage fetches one page of projectPipelinesQuery at *path. When
// the project is not found there, it is looked up by projectID and the page
// fetched again at its current path, which is stored in *path.
func (c *ReadClient) relocatingPage(projectID int64, path *string, variables map[string]any, options []gitlab.RequestOptionFunc) (*pipelineConnection, error) {
	connection, err := c.pipelinesPage(*path, variables, options)
	if err == nil {
		return connection, nil
	}

	if !IsNotFound(err) {
		return nil, err
	}

	moved, lookupErr := c.movedProjectPath(projectID, *path, options)
	if lookupErr != nil {
		return nil, lookupErr
	}

	if moved == "" {
		return nil, err
	}

	*path = moved
	variables["fullPath"] = moved

	return c.pipelinesPage(moved, variables, options)
}

// movedProjectPath returns the current path of the project with projectID,
// or an empty string when it still lives at fullPath.
func (c *ReadClient) movedProjectPath(projectID int64, fullPath string, options []gitlab.RequestOptionFunc) (string, error) {
	project, err := c.GetProject(projectID, nil, options...)
	if err != nil {
		return "", err
	}

	if project.PathWithNamespace == fullPath {
		return "", nil
	}

	return project.PathWithNamespace, nil
}

// pipelinesPage fetches one page of projectPipelinesQuery.
func (c *ReadClient) pipelinesPage(fullPath string, variables map[string]any, options []gitlab.RequestOptionFunc) (*pipelineConnection, error) {
	var page projectPipelinesResponse

	_, err := c.raw.GraphQL.Do(gitlab.GraphQLQuery{Query: projectPipelinesQuery, Variables: variables}, &page, options...)
	if err == nil {
		err = pageError(fullPath, &page)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to list pipelines of %s: %w", fullPath, err)
	}

	return &page.Data.Project.Pipelines, nil
}

// pageError reports the GraphQL errors of a page, or gitlab.ErrNotFound
// when the project is not visible.
func pageError(fullPath string, page *projectPipelinesResponse) error {
	if len(page.Errors) > 0 {
		messages := make([]string, 0, len(page.Errors))
		for _, e := range page.Errors {
			messages = append(messages, e.Message)
		}

		return fmt.Errorf("graphql: %s", strings.Join(messages, "; "))
	}

	if page.Data.Project == nil {
		return fmt.Errorf("project %s: %w", fullPath, gitlab.ErrNotFound)
	}

	return nil
}

// convertPipeline maps a GraphQL pipeline to the REST type.
func (c *ReadClient) convertPipeline(node *pipelineNode, projectID int64) (*gitlab.Pipeline, error) {
	pipelineID, err := globalIDNumber(node.ID)
	if err != nil {
		return nil, err
	}

	pipeline := &gitlab.Pipeline{
		ID:        pipelineID,
		ProjectID: projectID,
		Status:    strings.ToLower(node.Status),
		Ref:       node.Ref,
		CreatedAt: node.CreatedAt,
		UpdatedAt: node.UpdatedAt,
	}

	if node.User != nil {
		userID, userErr := globalIDNumber(node.User.ID)
		if userErr != nil {
			return nil, userErr
		}

		pipeline.User = &gitlab.BasicUser{
			ID:        userID,
			Username:  node.User.Username,
			AvatarURL: c.absoluteURL(node.User.AvatarURL),
		}
	}

	return pipeline, nil
}

// globalIDNumber returns the numeric ID ending a GraphQL global ID such as
// gid://gitlab/Ci::Pipeline/42.
func globalIDNumber(gid string) (int64, error) {
	raw := gid[strings.LastIndexByte(gid, '/')+1:]

	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("unexpected global ID %q: %w", gid, err)
	}

	return id, nil
}

// absoluteURL resolves a path-only URL against the instance's origin, so
// GraphQL avatars match the absolute URLs REST and webhooks report.
func (c *ReadClient) absoluteURL(raw string) string {
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return raw
	}

	base := c.raw.BaseURL()

	return (&url.URL{Scheme: base.Scheme, Host: base.Host}).String() + raw
}
