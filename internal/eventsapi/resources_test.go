package eventsapi

import (
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

func TestNormalizePipeline(t *testing.T) {
	t.Parallel()

	createdAt := time.Date(2024, time.May, 3, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		pipeline *gitlab.Pipeline
		want     []activity.Kind
	}{
		{
			name: "successful pipeline counts as both a run and a success",
			pipeline: &gitlab.Pipeline{
				ID: 1, ProjectID: 7, Status: "success", CreatedAt: &createdAt,
				User: &gitlab.BasicUser{ID: 10, Username: "alice"},
			},
			want: []activity.Kind{activity.KindPipelineRun, activity.KindPipelineSucceeded},
		},
		{
			name: "failed pipeline",
			pipeline: &gitlab.Pipeline{
				ID: 2, Status: "failed", User: &gitlab.BasicUser{ID: 10},
			},
			want: []activity.Kind{activity.KindPipelineRun, activity.KindPipelineFailed},
		},
		{
			name: "canceled pipeline still ran",
			pipeline: &gitlab.Pipeline{
				ID: 3, Status: "canceled", User: &gitlab.BasicUser{ID: 10},
			},
			want: []activity.Kind{activity.KindPipelineRun},
		},
		{
			name:     "pipeline with no triggering user has nobody to award",
			pipeline: &gitlab.Pipeline{ID: 4, Status: "success"},
			want:     []activity.Kind{},
		},
		{
			name:     "nil pipeline",
			pipeline: nil,
			want:     []activity.Kind{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			activities := NormalizePipeline(tc.pipeline)

			if len(activities) != len(tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, kindsOf(activities))
			}

			for i, kind := range tc.want {
				if activities[i].Kind != kind {
					t.Errorf("activity %d: expected %q, got %q", i, kind, activities[i].Kind)
				}
			}
		})
	}
}

func TestNormalizePipeline_CarriesActorAndTimestamp(t *testing.T) {
	t.Parallel()

	createdAt := time.Date(2024, time.May, 3, 10, 0, 0, 0, time.UTC)
	pipeline := &gitlab.Pipeline{
		ID: 1, ProjectID: 7, Status: "success", CreatedAt: &createdAt,
		User: &gitlab.BasicUser{ID: 10, Username: "alice"},
	}

	activities := NormalizePipeline(pipeline)

	if activities[0].ActorID != 10 || activities[0].ActorUsername != "alice" || activities[0].ProjectID != 7 {
		t.Errorf("expected the triggering user and project to be carried over, got %+v", activities[0])
	}

	if !activities[0].OccurredAt.Equal(createdAt) {
		t.Errorf("expected %s, got %s", createdAt, activities[0].OccurredAt)
	}
}

func TestNormalizeMergedMergeRequest_LandsForTheAuthor(t *testing.T) {
	t.Parallel()

	mergedAt := time.Date(2026, time.March, 4, 12, 30, 0, 0, time.UTC)

	activities := NormalizeMergedMergeRequest(&gitlab.BasicMergeRequest{
		ID: 55, ProjectID: 1, MergedAt: &mergedAt,
		Author:    &gitlab.BasicUser{ID: 99, Username: "carol", AvatarURL: "https://gitlab.example.com/c.png"},
		MergeUser: &gitlab.BasicUser{ID: 10, Username: "alice"},
	})

	if len(activities) != 1 {
		t.Fatalf("expected one landing, got %v", kindsOf(activities))
	}

	got := activities[0]
	if got.Kind != activity.KindMergeRequestLanded || got.ActorID != 99 || got.ActorUsername != "carol" {
		t.Errorf("expected the landing credited to carol, got %+v", got)
	}

	// The webhook path's key for the same merge.
	if got.DedupKey != "merge_request:55:landed" {
		t.Errorf("expected the webhook path's key, got %q", got.DedupKey)
	}

	if !got.OccurredAt.Equal(mergedAt) || got.ProjectID != 1 {
		t.Errorf("expected the merge time and project, got %v in %d", got.OccurredAt, got.ProjectID)
	}
}

func TestNormalizeMergedMergeRequest_NeedsAMergeAndAnAuthor(t *testing.T) {
	t.Parallel()

	mergedAt := time.Date(2026, time.March, 4, 12, 30, 0, 0, time.UTC)

	cases := map[string]*gitlab.BasicMergeRequest{
		"nil":        nil,
		"not merged": {ID: 55, Author: &gitlab.BasicUser{ID: 99}},
		"no author":  {ID: 55, MergedAt: &mergedAt},
		"author 0":   {ID: 55, MergedAt: &mergedAt, Author: &gitlab.BasicUser{}},
	}

	for name, mr := range cases {
		if got := NormalizeMergedMergeRequest(mr); len(got) != 0 {
			t.Errorf("%s: expected nothing, got %v", name, kindsOf(got))
		}
	}
}

func TestNormalizeRelease_CreditsTheAuthor(t *testing.T) {
	t.Parallel()

	createdAt := time.Date(2026, time.March, 2, 11, 0, 0, 0, time.UTC)
	releasedAt := createdAt.AddDate(-3, 0, 0)

	activities := NormalizeRelease(7, &gitlab.Release{
		TagName: "v1.0.0", CreatedAt: &createdAt, ReleasedAt: &releasedAt,
		Author: gitlab.BasicUser{ID: 10, Username: "alice"},
	})

	if len(activities) != 1 {
		t.Fatalf("expected one release, got %v", kindsOf(activities))
	}

	got := activities[0]
	if got.Kind != activity.KindReleasePublished || got.ActorID != 10 || got.DedupKey != "release:7:v1.0.0" || got.ProjectID != 7 {
		t.Errorf("unexpected release %+v", got)
	}

	// released_at is whatever its author typed; creation is when it happened.
	if !got.OccurredAt.Equal(createdAt) {
		t.Errorf("expected the creation time, got %v", got.OccurredAt)
	}
}

func TestNormalizeRelease_NeedsAnAuthorAndATag(t *testing.T) {
	t.Parallel()

	for name, release := range map[string]*gitlab.Release{
		"nil":       nil,
		"no author": {TagName: "v1"},
		"no tag":    {Author: gitlab.BasicUser{ID: 10}},
	} {
		if got := NormalizeRelease(7, release); len(got) != 0 {
			t.Errorf("%s: expected nothing, got %v", name, kindsOf(got))
		}
	}
}

func TestNormalizePipelineFix(t *testing.T) {
	t.Parallel()

	createdAt := time.Date(2026, time.March, 2, 11, 0, 0, 0, time.UTC)
	pipeline := func(status string) *gitlab.Pipeline {
		return &gitlab.Pipeline{
			ID: 600, ProjectID: 7, Ref: "main", Status: status, CreatedAt: &createdAt,
			User: &gitlab.BasicUser{ID: 10, Username: "alice"},
		}
	}

	fixed := NormalizePipelineFix(pipeline("success"), gitlab.Failed)
	if len(fixed) != 1 || fixed[0].Kind != activity.KindPipelineFixed || fixed[0].DedupKey != "pipeline:600:pipeline_fixed" || fixed[0].ActorID != 10 {
		t.Errorf("expected a pass after a failure to be a fix, got %+v", fixed)
	}

	for name, got := range map[string][]activity.Event{
		"pass after a pass":       NormalizePipelineFix(pipeline("success"), gitlab.Success),
		"pass, nothing prior":     NormalizePipelineFix(pipeline("success"), ""),
		"failure after a failure": NormalizePipelineFix(pipeline("failed"), gitlab.Failed),
		"nil":                     NormalizePipelineFix(nil, gitlab.Failed),
	} {
		if len(got) != 0 {
			t.Errorf("%s: expected no fix, got %v", name, kindsOf(got))
		}
	}
}

func wikiEvent(action string) *gitlab.ProjectEvent {
	return &gitlab.ProjectEvent{
		ID: 920, ProjectID: 7, AuthorID: 10, AuthorUsername: "alice",
		TargetType: "WikiPage::Meta", TargetID: 3, ActionName: action, CreatedAt: "2026-03-02T11:00:00Z",
		WikiPage: &gitlab.EventWikiPage{Slug: "home", Title: "Home"},
	}
}

func TestNormalizeWikiPageEvent_CountsACreation(t *testing.T) {
	t.Parallel()

	activities := NormalizeWikiPageEvent(wikiEvent("created"), "team/app")

	if len(activities) != 1 {
		t.Fatalf("expected one wiki page, got %v", kindsOf(activities))
	}

	got := activities[0]
	if got.Kind != activity.KindWikiPageCreated || got.ActorID != 10 || got.DedupKey != "wiki_page:team/app:home" {
		t.Errorf("unexpected wiki page %+v", got)
	}

	// The live path can't tie a page to a project ID, so neither does this.
	if got.ProjectID != 0 {
		t.Errorf("expected no project, got %d", got.ProjectID)
	}
}

func TestNormalizeWikiPageEvent_CountsOnlyCreations(t *testing.T) {
	t.Parallel()

	for _, action := range []string{"updated", "destroyed"} {
		if got := NormalizeWikiPageEvent(wikiEvent(action), "team/app"); len(got) != 0 {
			t.Errorf("action %q: expected nothing, got %v", action, kindsOf(got))
		}
	}
}

func TestNormalizeWikiPageEvent_NeedsAPageAPathAndAWikiTarget(t *testing.T) {
	t.Parallel()

	noPage := wikiEvent("created")
	noPage.WikiPage = nil

	issue := wikiEvent("created")
	issue.TargetType = "Issue"

	cases := map[string]struct {
		event *gitlab.ProjectEvent
		path  string
	}{
		"no page":    {noPage, "team/app"},
		"no path":    {wikiEvent("created"), ""},
		"not a wiki": {issue, "team/app"},
		"nil event":  {nil, "team/app"},
	}

	for name, tc := range cases {
		if got := NormalizeWikiPageEvent(tc.event, tc.path); len(got) != 0 {
			t.Errorf("%s: expected nothing, got %v", name, kindsOf(got))
		}
	}
}

func TestNormalizeProjectEvent_LeavesWikiPagesToTheirOwnNormalizer(t *testing.T) {
	t.Parallel()

	if got := NormalizeProjectEvent(wikiEvent("created")); len(got) != 0 {
		t.Errorf("expected nothing without the project's path, got %v", kindsOf(got))
	}
}
