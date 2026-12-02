package catalog

// pipelineTemplates returns the pipeline templates.
func pipelineTemplates() []Template {
	return []Template{
		{
			CriteriaKey: CriteriaPipelinesRun,
			Category:    CategoryCICD,
			Title:       "Pipeline Operator %s",
			Description: "Trigger %d pipelines.",
			First:       "Trigger your first pipeline.",
			AvatarPath:  "assets/pipes.png",
			Curve:       StandardMediumCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaPipelinesSucceeded,
			Category:    CategoryCICD,
			Title:       "All Green %s",
			Description: "Trigger %d pipelines that pass.",
			First:       "Trigger a pipeline that passes.",
			AvatarPath:  "assets/allgreen.png",
			Curve:       StandardMediumCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaPipelinesFailed,
			Category:    CategoryCICD,
			Title:       "Firefighter %s",
			Description: "Trigger %d pipelines that fail.",
			First:       "Trigger a pipeline that fails.",
			AvatarPath:  "assets/firefighter.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaPipelinesFixed,
			Category:    CategoryCICD,
			Title:       "Back to Green %s",
			Description: "Fix the build %d times: pass a pipeline on a branch whose last one failed.",
			First:       "Fix the build: pass a pipeline on a branch whose last one failed.",
			AvatarPath:  "assets/fixed.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
	}
}

// deliveryTemplates returns the CI job and deployment templates.
func deliveryTemplates() []Template {
	return []Template{
		{
			CriteriaKey: CriteriaJobsRun,
			Category:    CategoryCICD,
			Title:       "Assembly Line %s",
			Description: "Run %d CI jobs.",
			First:       "Run your first CI job.",
			AvatarPath:  "assets/gears.png",
			Curve:       StandardMediumCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaDeployments,
			Category:    CategoryCICD,
			Title:       "Ship It %s",
			Description: "Deploy %d times.",
			First:       "Deploy for the first time.",
			AvatarPath:  "assets/rocket.png",
			Curve:       StandardHardCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaDeploymentsSucceeded,
			Category:    CategoryCICD,
			Title:       "Stuck the Landing %s",
			Description: "Complete %d deployments successfully.",
			First:       "Complete a deployment successfully.",
			AvatarPath:  "assets/bullseye.png",
			Curve:       StandardHardCurve,
			MaxTier:     maxTier,
		},
	}
}

// collaborationTemplates returns the collaboration templates.
func collaborationTemplates() []Template {
	return []Template{
		{
			CriteriaKey: CriteriaEmojiAwarded,
			Category:    CategoryCollaboration,
			Title:       "Reaction Time %s",
			Description: "React to %d issues, merge requests, or comments.",
			First:       "React to an issue, a merge request, or a comment.",
			AvatarPath:  "assets/thumbsup.png",
			Curve:       StandardMediumCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaWikiPagesCreated,
			Category:    CategoryCollaboration,
			Title:       "Librarian %s",
			Description: "Create %d wiki pages.",
			First:       "Create your first wiki page.",
			AvatarPath:  "assets/librarian.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
		{
			// Counts distinct projects, not activity volume.
			CriteriaKey: CriteriaProjectsContributed,
			Category:    CategoryCollaboration,
			Title:       "Globetrotter %s",
			Description: "Contribute to %d projects.",
			First:       "Contribute to a project.",
			AvatarPath:  "assets/globe.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
	}
}

// engagementTemplates returns the engagement templates.
func engagementTemplates() []Template {
	return []Template{
		{
			CriteriaKey: CriteriaActiveDays,
			Category:    CategoryEngagement,
			Title:       "Regular %s",
			Description: "Be active on %d separate days.",
			First:       "Be active for a day.",
			AvatarPath:  "assets/mug.png",
			Curve:       StandardHardCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaActivityStreak,
			Category:    CategoryEngagement,
			Title:       "Connection Streak %s",
			Description: "Stay active %d days in a row.",
			First:       "Start a streak of active days.",
			AvatarPath:  "assets/streak.png",
			//nolint:mnd // the day counts are the catalog's data, not constants
			Curve:   Steps(1, 2, 3, 5, 7, 14, 30, 60, 100, 180, 365),
			MaxTier: maxTier,
		},
		{
			CriteriaKey: CriteriaNightOwlDays,
			Category:    CategoryEngagement,
			Title:       "Night Owl %s",
			Description: "Be active after midnight on %d separate days.",
			First:       "Be active after midnight.",
			AvatarPath:  "assets/owl.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
		{
			CriteriaKey: CriteriaEarlyBirdDays,
			Category:    CategoryEngagement,
			Title:       "Early Bird %s",
			Description: "Be active before dawn on %d separate days.",
			First:       "Be active before dawn.",
			AvatarPath:  "assets/bird.png",
			Curve:       StandardInfernalCurve,
			MaxTier:     maxTier,
		},
	}
}
