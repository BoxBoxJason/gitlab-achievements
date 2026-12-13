package gitlabclient

import (
	"errors"
	"iter"
	"slices"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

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
	outcomes, err := c.LastPipelineOutcomes(pid, ref, []int64{beforeID}, options...)
	if err != nil {
		return "", err
	}

	return outcomes[beforeID], nil
}

// LastPipelineOutcomes is LastPipelineOutcome for several pipelines of the
// same ref, answered from one newest-first listing of the ref. IDs without
// a finished predecessor are absent from the result.
//
// Proof: PIPE-1 in _proofs/Proofs/Sync/PipelineHistory.lean.
func (c *ReadClient) LastPipelineOutcomes(pid any, ref string, beforeIDs []int64, options ...gitlab.RequestOptionFunc) (map[int64]gitlab.BuildStateValue, error) {
	outcomes := make(map[int64]gitlab.BuildStateValue, len(beforeIDs))
	if len(beforeIDs) == 0 {
		return outcomes, nil
	}

	targets := slices.Clone(beforeIDs)
	slices.Sort(targets)
	slices.Reverse(targets)
	targets = slices.Compact(targets)

	perPage := int64(maxPerPage)
	if len(targets) == 1 {
		perPage = previousPipelinePage
	}

	opt := &gitlab.ListProjectPipelinesOptions{
		ListOptions: gitlab.ListOptions{PerPage: perPage},
		Ref:         &ref,
		OrderBy:     new("id"),
		Sort:        new("desc"),
	}

	history := newPipelineHistory(c.ListProjectPipelines(pid, opt, options...))
	defer history.stop()

	start := 0

	for _, beforeID := range targets {
		var err error

		start, err = history.firstBelow(start, beforeID)
		if err != nil {
			return nil, err
		}

		status, err := history.outcomeFrom(start)
		if err != nil {
			return nil, err
		}

		if status != "" {
			outcomes[beforeID] = status
		}
	}

	return outcomes, nil
}

// pipelineHistory buffers a newest-first pipeline listing, fetching pages
// only as they are reached.
type pipelineHistory struct {
	next  func() (*gitlab.PipelineInfo, error, bool)
	stop  func()
	seen  []*gitlab.PipelineInfo
	ended bool
}

// newPipelineHistory wraps a newest-first listing.
func newPipelineHistory(listing iter.Seq2[*gitlab.PipelineInfo, error]) *pipelineHistory {
	next, stop := iter.Pull2(listing)

	return &pipelineHistory{next: next, stop: stop}
}

// errListingEnded reports an index past the end of a pipelineHistory.
var errListingEnded = errors.New("pipeline listing ended")

// at returns the index-th pipeline, or errListingEnded past the end of the
// listing.
func (h *pipelineHistory) at(index int) (*gitlab.PipelineInfo, error) {
	for len(h.seen) <= index && !h.ended {
		info, err, ok := h.next()

		switch {
		case !ok:
			h.ended = true
		case err != nil:
			return nil, err
		default:
			h.seen = append(h.seen, info)
		}
	}

	if index < len(h.seen) {
		return h.seen[index], nil
	}

	return nil, errListingEnded
}

// firstBelow returns the index of the first pipeline from start on whose ID
// is below beforeID.
func (h *pipelineHistory) firstBelow(start int, beforeID int64) (int, error) {
	for index := start; ; index++ {
		info, err := h.at(index)
		if errors.Is(err, errListingEnded) {
			return index, nil
		}

		if err != nil || info.ID < beforeID {
			return index, err
		}
	}
}

// outcomeFrom returns the status of the first finished pipeline from start
// on, looking at most previousPipelineScan pipelines ahead.
func (h *pipelineHistory) outcomeFrom(start int) (gitlab.BuildStateValue, error) {
	for index := start; index < start+previousPipelineScan; index++ {
		info, err := h.at(index)
		if errors.Is(err, errListingEnded) {
			return "", nil
		}

		if err != nil {
			return "", err
		}

		status := gitlab.BuildStateValue(info.Status)
		if status == gitlab.Success || status == gitlab.Failed {
			return status, nil
		}
	}

	return "", nil
}
