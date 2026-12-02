package gitlabclient

import (
	"fmt"
	"iter"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// namespaceKindGroup is what GitLab reports as a project namespace's kind
// when the project belongs to a group rather than to a user.
const namespaceKindGroup = "group"

// ProjectOwnedByGroup reports whether a project lives in a group rather than
// in a user's personal namespace. A project without a reported namespace is
// not group-owned.
func ProjectOwnedByGroup(project *gitlab.Project) bool {
	return project != nil && project.Namespace != nil && project.Namespace.Kind == namespaceKindGroup
}

// GetProject retrieves a single project by ID or path.
func (c *ReadClient) GetProject(pid any, opt *gitlab.GetProjectOptions, options ...gitlab.RequestOptionFunc) (*gitlab.Project, error) {
	p, _, err := c.raw.Projects.GetProject(pid, opt, options...)
	if err != nil {
		return nil, fmt.Errorf("failed to get project: %w", err)
	}

	return p, nil
}

// ListProjects iterates every project matching opt.
func (c *ReadClient) ListProjects(opt *gitlab.ListProjectsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Project, error] {
	return iteratePages(func(reqOpts ...gitlab.RequestOptionFunc) ([]*gitlab.Project, *gitlab.Response, error) {
		return c.raw.Projects.ListProjects(opt, withExtra(options, reqOpts...)...)
	})
}
