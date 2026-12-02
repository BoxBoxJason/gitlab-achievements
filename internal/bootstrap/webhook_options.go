package bootstrap

import (
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// The desired configuration of this app's hooks: add and edit options for
// group and project hooks. Every event flag either API offers is set, and
// edits clear the custom webhook template. TestHookOptions_* checks the four
// stay consistent.

// addGroupHookOptions is the configuration a newly registered group hook
// gets.
func addGroupHookOptions(webhookURL, secret string) *gitlab.AddGroupHookOptions {
	return &gitlab.AddGroupHookOptions{
		Name:                      new(gitlabAchievementsWebhookName),
		URL:                       &webhookURL,
		Token:                     &secret,
		EnableSSLVerification:     new(true),
		PushEvents:                new(true),
		TagPushEvents:             new(true),
		MergeRequestsEvents:       new(true),
		IssuesEvents:              new(true),
		ConfidentialIssuesEvents:  new(true),
		NoteEvents:                new(true),
		ConfidentialNoteEvents:    new(true),
		PipelineEvents:            new(true),
		JobEvents:                 new(true),
		DeploymentEvents:          new(true),
		ReleasesEvents:            new(true),
		MilestoneEvents:           new(true),
		WikiPageEvents:            new(true),
		FeatureFlagEvents:         new(true),
		EmojiEvents:               new(true),
		VulnerabilityEvents:       new(true),
		ResourceAccessTokenEvents: new(true),
		ProjectEvents:             new(true),
		SubGroupEvents:            new(true),
		MemberEvents:              new(true),
	}
}

// editGroupHookOptions re-applies that same configuration to a group hook
// that already exists, healing any drift.
func editGroupHookOptions(webhookURL, secret string) *gitlab.EditGroupHookOptions {
	return &gitlab.EditGroupHookOptions{
		Name:                      new(gitlabAchievementsWebhookName),
		URL:                       &webhookURL,
		Token:                     &secret,
		CustomWebhookTemplate:     new(""),
		EnableSSLVerification:     new(true),
		PushEvents:                new(true),
		TagPushEvents:             new(true),
		MergeRequestsEvents:       new(true),
		IssuesEvents:              new(true),
		ConfidentialIssuesEvents:  new(true),
		NoteEvents:                new(true),
		ConfidentialNoteEvents:    new(true),
		PipelineEvents:            new(true),
		JobEvents:                 new(true),
		DeploymentEvents:          new(true),
		ReleasesEvents:            new(true),
		MilestoneEvents:           new(true),
		WikiPageEvents:            new(true),
		FeatureFlagEvents:         new(true),
		EmojiEvents:               new(true),
		VulnerabilityEvents:       new(true),
		ResourceAccessTokenEvents: new(true),
		ProjectEvents:             new(true),
		SubGroupEvents:            new(true),
		MemberEvents:              new(true),
	}
}

// addProjectHookOptions is the configuration a newly registered project
// hook gets.
func addProjectHookOptions(webhookURL, secret string) *gitlab.AddProjectHookOptions {
	return &gitlab.AddProjectHookOptions{
		Name:                      new(gitlabAchievementsWebhookName),
		URL:                       &webhookURL,
		Token:                     &secret,
		EnableSSLVerification:     new(true),
		PushEvents:                new(true),
		TagPushEvents:             new(true),
		MergeRequestsEvents:       new(true),
		IssuesEvents:              new(true),
		ConfidentialIssuesEvents:  new(true),
		NoteEvents:                new(true),
		ConfidentialNoteEvents:    new(true),
		PipelineEvents:            new(true),
		JobEvents:                 new(true),
		DeploymentEvents:          new(true),
		ReleasesEvents:            new(true),
		MilestoneEvents:           new(true),
		WikiPageEvents:            new(true),
		FeatureFlagEvents:         new(true),
		EmojiEvents:               new(true),
		VulnerabilityEvents:       new(true),
		ResourceAccessTokenEvents: new(true),
		ResourceDeployTokenEvents: new(true),
	}
}

// editProjectHookOptions re-applies that same configuration to a project
// hook that already exists, healing any drift.
func editProjectHookOptions(webhookURL, secret string) *gitlab.EditProjectHookOptions {
	return &gitlab.EditProjectHookOptions{
		Name:                      new(gitlabAchievementsWebhookName),
		URL:                       &webhookURL,
		Token:                     &secret,
		CustomWebhookTemplate:     new(""),
		EnableSSLVerification:     new(true),
		PushEvents:                new(true),
		TagPushEvents:             new(true),
		MergeRequestsEvents:       new(true),
		IssuesEvents:              new(true),
		ConfidentialIssuesEvents:  new(true),
		NoteEvents:                new(true),
		ConfidentialNoteEvents:    new(true),
		PipelineEvents:            new(true),
		JobEvents:                 new(true),
		DeploymentEvents:          new(true),
		ReleasesEvents:            new(true),
		MilestoneEvents:           new(true),
		WikiPageEvents:            new(true),
		FeatureFlagEvents:         new(true),
		EmojiEvents:               new(true),
		VulnerabilityEvents:       new(true),
		ResourceAccessTokenEvents: new(true),
		ResourceDeployTokenEvents: new(true),
	}
}
