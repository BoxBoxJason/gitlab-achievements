package gitlabclient

import (
	"fmt"
	"iter"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// maxPerPage is the largest page size GitLab serves.
const maxPerPage = 100

// ListCommits iterates every commit matching opt.
func (c *ReadClient) ListCommits(pid any, opt *gitlab.ListCommitsOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Commit, error] {
	return iteratePages(func(reqOpts ...gitlab.RequestOptionFunc) ([]*gitlab.Commit, *gitlab.Response, error) {
		return c.raw.Commits.ListCommits(pid, opt, withExtra(options, reqOpts...)...)
	})
}

// NewestCommits lists up to limit commits of revision, a ref or a
// "from..to" range, newest first, in a single request.
func (c *ReadClient) NewestCommits(pid any, revision string, limit int64, options ...gitlab.RequestOptionFunc) ([]*gitlab.Commit, error) {
	opt := &gitlab.ListCommitsOptions{
		ListOptions: gitlab.ListOptions{PerPage: min(max(limit, 1), maxPerPage)},
		RefName:     &revision,
	}

	commits, _, err := c.raw.Commits.ListCommits(pid, opt, options...)
	if err != nil {
		return nil, fmt.Errorf("failed to list commits of %s: %w", revision, err)
	}

	return commits, nil
}
