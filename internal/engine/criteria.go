package engine

import (
	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
)

// kindCriteria maps each activity kind onto the cumulative criteria it
// advances. Kinds without an entry are ignored.
//
//nolint:gochecknoglobals // a package-level lookup table, read-only after init
var kindCriteria = map[activity.Kind][]string{
	activity.KindCommit:                 {catalog.CriteriaCommits},
	activity.KindPush:                   {catalog.CriteriaPushes},
	activity.KindBranchCreated:          {catalog.CriteriaBranchesCreated},
	activity.KindTagCreated:             {catalog.CriteriaTagsCreated},
	activity.KindReleasePublished:       {catalog.CriteriaReleasesPublished},
	activity.KindMergeRequestOpened:     {catalog.CriteriaMergeRequestsOpened},
	activity.KindMergeRequestMerged:     {catalog.CriteriaMergeRequestsMerged},
	activity.KindMergeRequestMergedFast: {catalog.CriteriaMergeRequestsMergedFast},
	activity.KindMergeRequestLanded:     {catalog.CriteriaMergeRequestsLanded},
	activity.KindMergeRequestApproved:   {catalog.CriteriaMergeRequestsApproved},
	activity.KindMergeRequestClosed:     {catalog.CriteriaMergeRequestsClosed},
	activity.KindIssueOpened:            {catalog.CriteriaIssuesOpened},
	activity.KindIssueClosed:            {catalog.CriteriaIssuesClosed},
	activity.KindIncidentClosed:         {catalog.CriteriaIncidentsClosed},
	activity.KindVulnerabilityResolved:  {catalog.CriteriaVulnerabilitiesResolved},
	activity.KindMilestoneClosed:        {catalog.CriteriaMilestonesClosed},
	activity.KindComment:                {catalog.CriteriaComments},
	activity.KindReviewComment:          {catalog.CriteriaReviewComments},
	activity.KindDiscussionResolved:     {catalog.CriteriaDiscussionsResolved},
	activity.KindPipelineRun:            {catalog.CriteriaPipelinesRun},
	activity.KindPipelineSucceeded:      {catalog.CriteriaPipelinesSucceeded},
	activity.KindPipelineFailed:         {catalog.CriteriaPipelinesFailed},
	activity.KindPipelineFixed:          {catalog.CriteriaPipelinesFixed},
	activity.KindJobRun:                 {catalog.CriteriaJobsRun},
	activity.KindDeployment:             {catalog.CriteriaDeployments},
	activity.KindDeploymentSucceeded:    {catalog.CriteriaDeploymentsSucceeded},
	activity.KindEmojiAwarded:           {catalog.CriteriaEmojiAwarded},
	activity.KindWikiPageCreated:        {catalog.CriteriaWikiPagesCreated},
}

// criteriaFor returns the criteria keys kind advances, or nil.
func criteriaFor(kind activity.Kind) []string {
	return kindCriteria[kind]
}

// absentKinds are the kinds whose actor was not active when they happened.
// They do not feed the day-derived criteria.
//
//nolint:gochecknoglobals // a package-level lookup table, read-only after init
var absentKinds = map[activity.Kind]bool{
	activity.KindMergeRequestLanded: true,
}

// presentFor reports whether kind's actor was active when it happened.
func presentFor(kind activity.Kind) bool {
	return !absentKinds[kind]
}
