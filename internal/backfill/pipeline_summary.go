package backfill

import (
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
)

// pipelineSummary holds the pipeline fields the walk reads. Refs, statuses
// and users are shared between summaries.
type pipelineSummary struct {
	createdAt time.Time
	user      *gitlab.BasicUser
	ref       string
	status    string
	id        int64
}

// restPipeline returns the summary as a pipeline of the project.
func (summary *pipelineSummary) restPipeline(projectID int64) *gitlab.Pipeline {
	pipeline := &gitlab.Pipeline{
		ID:        summary.id,
		ProjectID: projectID,
		Status:    summary.status,
		Ref:       summary.ref,
		User:      summary.user,
	}

	if !summary.createdAt.IsZero() {
		createdAt := summary.createdAt
		pipeline.CreatedAt = &createdAt
	}

	return pipeline
}

// summaryBuilder turns pipelines into summaries, sharing repeated refs,
// statuses and users.
type summaryBuilder struct {
	strings map[string]string
	users   map[int64]*gitlab.BasicUser
}

// summarize returns the summary of a pipeline.
func (b *summaryBuilder) summarize(pipeline *gitlab.Pipeline) pipelineSummary {
	return pipelineSummary{
		id:        pipeline.ID,
		createdAt: eventsapi.TimeOrZero(pipeline.CreatedAt),
		ref:       b.intern(pipeline.Ref),
		status:    b.intern(pipeline.Status),
		user:      b.user(pipeline.User),
	}
}

// intern returns the shared copy of value.
func (b *summaryBuilder) intern(value string) string {
	if shared, ok := b.strings[value]; ok {
		return shared
	}

	b.strings[value] = value

	return value
}

// user returns the shared copy of user, keyed on its ID.
func (b *summaryBuilder) user(user *gitlab.BasicUser) *gitlab.BasicUser {
	if user == nil {
		return nil
	}

	if shared, ok := b.users[user.ID]; ok {
		return shared
	}

	shared := &gitlab.BasicUser{ID: user.ID, Username: user.Username, AvatarURL: user.AvatarURL}
	b.users[user.ID] = shared

	return shared
}
