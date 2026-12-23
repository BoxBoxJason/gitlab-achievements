package catalog

// templates is the achievement catalog, in display order.
//
//nolint:gochecknoglobals // a package-level lookup table, read-only after init
var templates = []Template{
	stacking(CriteriaCommits, CategoryGit, "commit", "Committer", "Author %d commits.", "Author your first commit.", StandardHardCurve),
	stacking(CriteriaPushes, CategoryGit, "push", "Product Shipping", "Push %d times.", "Push for the first time.", StandardInfernalCurve),
	stacking(CriteriaBranchesCreated, CategoryGit, "branch", "Friend of the Trees", "Create %d branches.", "Create your first branch.", StandardInfernalCurve),
	stacking(CriteriaTagsCreated, CategoryGit, "tag", "Tagger", "Create %d tags.", "Create your first tag.", StandardInfernalCurve),
	stacking(CriteriaReleasesPublished, CategoryGit, "release", "Release Manager", "Publish %d releases.", "Publish your first release.", StandardInfernalCurve),

	stacking(CriteriaMergeRequestsOpened, CategoryMergeRequests, "mropen", "Merge Request Opener", "Open %d merge requests.", "Open your first merge request.", StandardHardCurve),
	stacking(CriteriaMergeRequestsMerged, CategoryMergeRequests, "merge", "Merger", "Merge %d merge requests.", "Merge your first merge request.", StandardInfernalCurve),
	// Credits the author of the merged merge request.
	stacking(CriteriaMergeRequestsLanded, CategoryMergeRequests, "landed", "Patch Accepted", "Have %d of your merge requests merged.", "Have your first merge request merged.", StandardHardCurve),
	stacking(CriteriaMergeRequestsApproved, CategoryMergeRequests, "stamp", "Stamp of Approval", "Approve %d merge requests.", "Approve your first merge request.", StandardInfernalCurve),
	stacking(CriteriaMergeRequestsClosed, CategoryMergeRequests, "reject", "Second Thoughts", "Close %d merge requests without merging them.", "Close a merge request without merging it.", StandardInfernalCurve),
	stacking(CriteriaMergeRequestsMergedFast, CategoryMergeRequests, "stopwatch", "Rubber Stamp", "Merge %d merge requests within an hour of them being opened.", "Merge a merge request within an hour of it being opened.", StandardInfernalCurve),
	stacking(CriteriaComments, CategoryMergeRequests, "comment", "Commentator", "Leave %d comments.", "Leave your first comment.", StandardMediumCurve),
	// Counts only comments on merge request diffs.
	stacking(CriteriaReviewComments, CategoryMergeRequests, "review", "Code Reviewer", "Leave %d comments on merge request diffs.", "Leave your first comment on a merge request diff.", StandardMediumCurve),
	stacking(CriteriaDiscussionsResolved, CategoryMergeRequests, "resolved", "Loose Ends", "Resolve %d review discussions.", "Resolve your first review discussion.", StandardHardCurve),

	stacking(CriteriaIssuesOpened, CategoryIssues, "bug", "Issue Opener", "Open %d issues.", "Open your first issue.", StandardHardCurve),
	stacking(CriteriaIssuesClosed, CategoryIssues, "fix", "Problem Solver", "Close %d issues.", "Close your first issue.", StandardHardCurve),
	stacking(CriteriaIncidentsClosed, CategoryIssues, "siren", "Incident Responder", "Close %d incidents.", "Close your first incident.", StandardInfernalCurve),
	stacking(CriteriaVulnerabilitiesResolved, CategoryIssues, "shield", "Bug Hunter", "Resolve %d vulnerabilities.", "Resolve your first vulnerability.", StandardInfernalCurve),
	stacking(CriteriaMilestonesClosed, CategoryIssues, "flag", "Finish Line", "Close %d project milestones.", "Close your first project milestone.", StandardInfernalCurve),

	stacking(CriteriaPipelinesRun, CategoryCICD, "pipes", "Pipeline Operator", "Trigger %d pipelines.", "Trigger your first pipeline.", StandardMediumCurve),
	stacking(CriteriaPipelinesSucceeded, CategoryCICD, "allgreen", "All Green", "Trigger %d pipelines that pass.", "Trigger a pipeline that passes.", StandardMediumCurve),
	stacking(CriteriaPipelinesFailed, CategoryCICD, "firefighter", "Firefighter", "Trigger %d pipelines that fail.", "Trigger a pipeline that fails.", StandardInfernalCurve),
	stacking(CriteriaPipelinesFixed, CategoryCICD, "fixed", "Back to Green", "Fix the build %d times: pass a pipeline on a branch whose last one failed.", "Fix the build: pass a pipeline on a branch whose last one failed.", StandardInfernalCurve),
	stacking(CriteriaJobsRun, CategoryCICD, "gears", "Assembly Line", "Run %d CI jobs.", "Run your first CI job.", StandardMediumCurve),
	stacking(CriteriaDeployments, CategoryCICD, "rocket", "Ship It", "Deploy %d times.", "Deploy for the first time.", StandardHardCurve),
	stacking(CriteriaDeploymentsSucceeded, CategoryCICD, "bullseye", "Stuck the Landing", "Complete %d deployments successfully.", "Complete a deployment successfully.", StandardHardCurve),

	stacking(CriteriaEmojiAwarded, CategoryCollaboration, "thumbsup", "Reaction Time", "React to %d issues, merge requests, or comments.", "React to an issue, a merge request, or a comment.", StandardMediumCurve),
	stacking(CriteriaWikiPagesCreated, CategoryCollaboration, "librarian", "Librarian", "Create %d wiki pages.", "Create your first wiki page.", StandardInfernalCurve),
	// Counts distinct projects, not activity volume.
	stacking(CriteriaProjectsContributed, CategoryCollaboration, "globe", "Globetrotter", "Contribute to %d projects.", "Contribute to a project.", StandardInfernalCurve),

	stacking(CriteriaActiveDays, CategoryEngagement, "mug", "Regular", "Be active on %d separate days.", "Be active for a day.", StandardHardCurve),
	//nolint:mnd // the day counts are the catalog's data, not constants
	stacking(CriteriaActivityStreak, CategoryEngagement, "streak", "Connection Streak", "Stay active %d days in a row.", "Start a streak of active days.", Steps(1, 2, 3, 5, 7, 14, 30, 60, 100, 180, 365)),
	stacking(CriteriaNightOwlDays, CategoryEngagement, "owl", "Night Owl", "Be active after midnight on %d separate days.", "Be active after midnight.", StandardInfernalCurve),
	stacking(CriteriaEarlyBirdDays, CategoryEngagement, "bird", "Early Bird", "Be active before dawn on %d separate days.", "Be active before dawn.", StandardInfernalCurve),
}

// stacking returns a template covering every tier, drawn from the embedded
// asset named avatar.
func stacking(criteriaKey, category, avatar, title, description, first string, curve Curve) Template {
	return Template{
		CriteriaKey: criteriaKey,
		Category:    category,
		Title:       title + " %s",
		Description: description,
		First:       first,
		AvatarPath:  "assets/" + avatar + ".png",
		Curve:       curve,
		MaxTier:     maxTier,
	}
}
