package gitlabclient

import (
	"fmt"
	"iter"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// GetPipeline retrieves a single pipeline by ID.
func (c *ReadClient) GetPipeline(pid any, pipeline int64, options ...gitlab.RequestOptionFunc) (*gitlab.Pipeline, error) {
	p, _, err := c.raw.Pipelines.GetPipeline(pid, pipeline, options...)
	if err != nil {
		return nil, fmt.Errorf("failed to get pipeline: %w", err)
	}

	return p, nil
}

// ListProjectPipelines iterates every pipeline in a project matching opt.
func (c *ReadClient) ListProjectPipelines(pid any, opt *gitlab.ListProjectPipelinesOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.PipelineInfo, error] {
	return iteratePages(func(reqOpts ...gitlab.RequestOptionFunc) ([]*gitlab.PipelineInfo, *gitlab.Response, error) {
		return c.raw.Pipelines.ListProjectPipelines(pid, opt, withExtra(options, reqOpts...)...)
	})
}

// previousPipelineScan bounds how many older pipelines on a ref
// LastPipelineOutcome looks through.
const previousPipelineScan = 50

// previousPipelinePage is the page size LastPipelineOutcome requests.
const previousPipelinePage = 20

// LastPipelineOutcome reports how the most recent finished pipeline on ref
// before beforeID ended: gitlab.Success or gitlab.Failed. Canceled, skipped
// and running pipelines are skipped. It reports an empty status when none is
// found within previousPipelineScan pipelines.
func (c *ReadClient) LastPipelineOutcome(pid any, ref string, beforeID int64, options ...gitlab.RequestOptionFunc) (gitlab.BuildStateValue, error) {
	opt := &gitlab.ListProjectPipelinesOptions{
		ListOptions: gitlab.ListOptions{PerPage: previousPipelinePage},
		Ref:         &ref,
		OrderBy:     new("id"),
		Sort:        new("desc"),
	}

	scanned := 0

	for info, err := range c.ListProjectPipelines(pid, opt, options...) {
		if err != nil {
			return "", err
		}

		if info.ID >= beforeID {
			continue
		}

		status := gitlab.BuildStateValue(info.Status)
		if status == gitlab.Success || status == gitlab.Failed {
			return status, nil
		}

		scanned++
		if scanned >= previousPipelineScan {
			break
		}
	}

	return "", nil
}
