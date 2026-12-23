package gitlabclient

import (
	"iter"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// ListProjectVisibleEvents iterates a project's visible events matching opt.
func (c *ReadClient) ListProjectVisibleEvents(pid any, opt *gitlab.ListProjectVisibleEventsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.ProjectEvent, error] {
	return iteratePages(func(reqOpts ...gitlab.RequestOptionFunc) ([]*gitlab.ProjectEvent, *gitlab.Response, error) {
		return c.raw.Events.ListProjectVisibleEvents(pid, opt, withExtra(options, reqOpts...)...)
	})
}
