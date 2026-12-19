// Package catalog defines the achievement definitions this app maintains in
// GitLab.
//
// The catalog is generated from templates: each template pairs one criteria
// with a difficulty curve and expands into a run of tiers (Committer I, II,
// III, ...). Every tier is a separate GitLab achievement; tiers and EXP only
// exist in this app's database.
package catalog

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"
)

//go:embed assets/*.png
var avatarAssets embed.FS

// Criteria keys identify the progress counters achievements are earned
// from.
//
// Deployments, jobs, emoji reactions, discussion resolutions, fast merges,
// closed incidents and resolved vulnerabilities are only reported by webhooks,
// not by the Events API the backfill reads.
const (
	CriteriaCommits                 = "commits"
	CriteriaPushes                  = "pushes"
	CriteriaBranchesCreated         = "branches_created"
	CriteriaTagsCreated             = "tags_created"
	CriteriaReleasesPublished       = "releases_published"
	CriteriaMergeRequestsOpened     = "merge_requests_opened"
	CriteriaMergeRequestsMerged     = "merge_requests_merged"
	CriteriaMergeRequestsLanded     = "merge_requests_landed"
	CriteriaMergeRequestsApproved   = "merge_requests_approved"
	CriteriaMergeRequestsClosed     = "merge_requests_closed"
	CriteriaMergeRequestsMergedFast = "merge_requests_merged_fast"
	CriteriaComments                = "comments"
	CriteriaReviewComments          = "review_comments"
	CriteriaDiscussionsResolved     = "discussions_resolved"
	CriteriaIssuesOpened            = "issues_opened"
	CriteriaIssuesClosed            = "issues_closed"
	CriteriaIncidentsClosed         = "incidents_closed"
	CriteriaVulnerabilitiesResolved = "vulnerabilities_resolved"
	CriteriaMilestonesClosed        = "milestones_closed"
	CriteriaPipelinesRun            = "pipelines_run"
	CriteriaPipelinesSucceeded      = "pipelines_succeeded"
	CriteriaPipelinesFailed         = "pipelines_failed"
	CriteriaPipelinesFixed          = "pipelines_fixed"
	CriteriaJobsRun                 = "jobs_run"
	CriteriaDeployments             = "deployments"
	CriteriaDeploymentsSucceeded    = "deployments_succeeded"
	CriteriaEmojiAwarded            = "emoji_awarded"
	CriteriaWikiPagesCreated        = "wiki_pages_created"
	CriteriaProjectsContributed     = "projects_contributed"
	CriteriaActiveDays              = "active_days"
	CriteriaActivityStreak          = "activity_streak"
	CriteriaNightOwlDays            = "night_owl_days"
	CriteriaEarlyBirdDays           = "early_bird_days"
)

// Categories group related criteria for display, in the order they are
// meant to be shown.
const (
	CategoryGit           = "git"
	CategoryMergeRequests = "merge_requests"
	CategoryIssues        = "issues"
	CategoryCICD          = "ci_cd"
	CategoryCollaboration = "collaboration"
	CategoryEngagement    = "engagement"
)

// Criteria describes one criteria apart from its tiers. AvatarPath is the
// art every tier's badge is drawn from, empty when it has none.
type Criteria struct {
	Key        string
	Category   string
	Title      string
	AvatarPath string
}

// AllCriteria lists every criteria in the catalog, in catalog order.
func AllCriteria() []Criteria {
	criteria := make([]Criteria, 0, len(templates))

	for i := range templates {
		template := &templates[i]

		criteria = append(criteria, Criteria{
			Key:        template.CriteriaKey,
			Category:   template.Category,
			Title:      strings.TrimSpace(fmt.Sprintf(template.Title, "")),
			AvatarPath: template.AvatarPath,
		})
	}

	return criteria
}

// OpenAvatar opens an embedded avatar asset by its path.
func OpenAvatar(path string) (fs.File, error) {
	f, err := avatarAssets.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open avatar asset %q: %w", path, err)
	}

	return f, nil
}

// readAvatar reads an embedded avatar asset by its path.
func readAvatar(path string) ([]byte, error) {
	data, err := fs.ReadFile(avatarAssets, path)
	if err != nil {
		return nil, fmt.Errorf("failed to read avatar asset %q: %w", path, err)
	}

	return data, nil
}

// Entry describes one tier of one criteria: what GitLab shows (Name,
// Description, avatar), the counter value that earns it (Threshold) and the
// EXP it is worth, which is only stored locally.
type Entry struct {
	CriteriaKey string
	Name        string
	Description string
	AvatarPath  string
	Tier        int64
	Threshold   int64
	Exp         int64
}

// HasAvatar reports whether entry has an avatar image configured.
func (e *Entry) HasAvatar() bool {
	return e.AvatarPath != ""
}

// Avatar returns entry's badge: its criteria's art with the tier marker
// drawn on. It must only be called when HasAvatar reports true.
func (e *Entry) Avatar() (Avatar, error) {
	rendered, err := renderBadge(e.AvatarPath, e.Tier)
	if err != nil {
		return Avatar{}, fmt.Errorf("%s tier %d: %w", e.CriteriaKey, e.Tier, err)
	}

	return rendered, nil
}

// AvatarKey is the Key of entry's Avatar, or empty when entry has no
// avatar.
func (e *Entry) AvatarKey() (string, error) {
	if !e.HasAvatar() {
		return "", nil
	}

	rendered, err := e.Avatar()
	if err != nil {
		return "", err
	}

	return rendered.Key, nil
}

// V1 returns every achievement the app maintains, one Entry per tier of
// each criteria.
//
// Proof: CAT-1, CAT-3, CAT-5 in _proofs/Proofs/Catalog/Tables.lean.
func V1() []Entry {
	entries := make([]Entry, 0, len(templates)*(maxTier+1))

	for i := range templates {
		entries = append(entries, templates[i].Expand()...)
	}

	return entries
}
