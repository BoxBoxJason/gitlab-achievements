package catalog

import (
	"slices"
)

// templates is the achievement catalog, in display order.
//
//nolint:gochecknoglobals // a package-level lookup table, read-only after init
var templates = slices.Concat(
	gitTemplates(),
	mergeRequestTemplates(),
	reviewTemplates(),
	issueTemplates(),
	pipelineTemplates(),
	deliveryTemplates(),
	collaborationTemplates(),
	engagementTemplates(),
)

// gitTemplates returns the git templates.
func gitTemplates() []Template {
	return []Template{
		{
			CriteriaKey: CriteriaCommits,
			Category:    CategoryGit,
			Title:       "Committer %s",
			Description: "Author %d commits.",
			First:       "Author your first commit.",
			AvatarPath:  "assets/commit.png",
			Curve:       StandardHardCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaPushes,
			Category:    CategoryGit,
			Title:       "Product Shipping %s",
			Description: "Push %d times.",
			First:       "Push for the first time.",
			AvatarPath:  "assets/push.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaBranchesCreated,
			Category:    CategoryGit,
			Title:       "Friend of the Trees %s",
			Description: "Create %d branches.",
			First:       "Create your first branch.",
			AvatarPath:  "assets/branch.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaTagsCreated,
			Category:    CategoryGit,
			Title:       "Tagger %s",
			Description: "Create %d tags.",
			First:       "Create your first tag.",
			AvatarPath:  "assets/tag.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaReleasesPublished,
			Category:    CategoryGit,
			Title:       "Release Manager %s",
			Description: "Publish %d releases.",
			First:       "Publish your first release.",
			AvatarPath:  "assets/release.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
	}
}

// mergeRequestTemplates returns the merge request templates.
func mergeRequestTemplates() []Template {
	return []Template{
		{
			CriteriaKey: CriteriaMergeRequestsOpened,
			Category:    CategoryMergeRequests,
			Title:       "Merge Request Opener %s",
			Description: "Open %d merge requests.",
			First:       "Open your first merge request.",
			AvatarPath:  "assets/mropen.png",
			Curve:       StandardHardCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaMergeRequestsMerged,
			Category:    CategoryMergeRequests,
			Title:       "Merger %s",
			Description: "Merge %d merge requests.",
			First:       "Merge your first merge request.",
			AvatarPath:  "assets/merge.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
		{
			// Credits the author of the merged merge request.
			CriteriaKey: CriteriaMergeRequestsLanded,
			Category:    CategoryMergeRequests,
			Title:       "Patch Accepted %s",
			Description: "Have %d of your merge requests merged.",
			First:       "Have your first merge request merged.",
			AvatarPath:  "assets/landed.png",
			Curve:       StandardHardCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaMergeRequestsApproved,
			Category:    CategoryMergeRequests,
			Title:       "Stamp of Approval %s",
			Description: "Approve %d merge requests.",
			First:       "Approve your first merge request.",
			AvatarPath:  "assets/stamp.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaMergeRequestsClosed,
			Category:    CategoryMergeRequests,
			Title:       "Second Thoughts %s",
			Description: "Close %d merge requests without merging them.",
			First:       "Close a merge request without merging it.",
			AvatarPath:  "assets/reject.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
	}
}

// reviewTemplates returns the review templates.
func reviewTemplates() []Template {
	return []Template{
		{
			CriteriaKey: CriteriaMergeRequestsMergedFast,
			Category:    CategoryMergeRequests,
			Title:       "Rubber Stamp %s",
			Description: "Merge %d merge requests within an hour of them being opened.",
			First:       "Merge a merge request within an hour of it being opened.",
			AvatarPath:  "assets/stopwatch.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaComments,
			Category:    CategoryMergeRequests,
			Title:       "Commentator %s",
			Description: "Leave %d comments.",
			First:       "Leave your first comment.",
			AvatarPath:  "assets/comment.png",
			Curve:       StandardMediumCurve,
			MaxTier:     maxTier,
		},
		{
			// Counts only comments on merge request diffs.
			CriteriaKey: CriteriaReviewComments,
			Category:    CategoryMergeRequests,
			Title:       "Code Reviewer %s",
			Description: "Leave %d comments on merge request diffs.",
			First:       "Leave your first comment on a merge request diff.",
			AvatarPath:  "assets/review.png",
			Curve:       StandardMediumCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaDiscussionsResolved,
			Category:    CategoryMergeRequests,
			Title:       "Loose Ends %s",
			Description: "Resolve %d review discussions.",
			First:       "Resolve your first review discussion.",
			AvatarPath:  "assets/resolved.png",
			Curve:       StandardHardCurve,
			MaxTier:     maxTier,
		},
	}
}

// issueTemplates returns the issue templates.
func issueTemplates() []Template {
	return []Template{
		{
			CriteriaKey: CriteriaIssuesOpened,
			Category:    CategoryIssues,
			Title:       "Issue Opener %s",
			Description: "Open %d issues.",
			First:       "Open your first issue.",
			AvatarPath:  "assets/bug.png",
			Curve:       StandardHardCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaIssuesClosed,
			Category:    CategoryIssues,
			Title:       "Problem Solver %s",
			Description: "Close %d issues.",
			First:       "Close your first issue.",
			AvatarPath:  "assets/fix.png",
			Curve:       StandardHardCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaIncidentsClosed,
			Category:    CategoryIssues,
			Title:       "Incident Responder %s",
			Description: "Close %d incidents.",
			First:       "Close your first incident.",
			AvatarPath:  "assets/siren.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaVulnerabilitiesResolved,
			Category:    CategoryIssues,
			Title:       "Bug Hunter %s",
			Description: "Resolve %d vulnerabilities.",
			First:       "Resolve your first vulnerability.",
			AvatarPath:  "assets/shield.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaMilestonesClosed,
			Category:    CategoryIssues,
			Title:       "Finish Line %s",
			Description: "Close %d project milestones.",
			First:       "Close your first project milestone.",
			AvatarPath:  "assets/flag.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
	}
}
