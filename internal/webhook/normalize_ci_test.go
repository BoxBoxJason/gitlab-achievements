package webhook

import (
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
)

func TestNormalize_PipelineRunAndOutcome(t *testing.T) {
	t.Parallel()

	cases := map[string][]activity.Kind{
		"success": {activity.KindPipelineRun, activity.KindPipelineSucceeded},
		"failed":  {activity.KindPipelineRun, activity.KindPipelineFailed},
		"running": {activity.KindPipelineRun},
		"skipped": {activity.KindPipelineRun},
	}

	for status, want := range cases {
		events := normalize(&gitlab.PipelineEvent{
			User:             &gitlab.EventUser{ID: 10, Username: "alice"},
			Project:          gitlab.PipelineEventProject{ID: 1},
			ObjectAttributes: gitlab.PipelineEventObjectAttributes{ID: 500, Status: status},
		}, receivedAt)

		if len(events) != len(want) {
			t.Errorf("status %q: expected %v, got %v", status, want, kindsOf(events))
		}
	}
}

func TestNormalize_PipelineKeysMatchTheBackfillsForTheSamePipeline(t *testing.T) {
	t.Parallel()

	// Pipelines are the one resource both paths can identify the same way,
	// so a pipeline seen by history and live ingestion must count once. The
	// backfill derives "pipeline:<id>:<kind>" for the same record.
	events := normalize(&gitlab.PipelineEvent{
		User:             &gitlab.EventUser{ID: 10, Username: "alice"},
		Project:          gitlab.PipelineEventProject{ID: 1},
		ObjectAttributes: gitlab.PipelineEventObjectAttributes{ID: 500, Status: "success"},
	}, receivedAt)

	run := findKind(t, events, activity.KindPipelineRun)
	if run.DedupKey != "pipeline:500:pipeline_run" {
		t.Errorf("expected the key the backfill derives, got %q", run.DedupKey)
	}
}

func TestNormalize_PipelineTransitionsOfOneRunShareTheirKeys(t *testing.T) {
	t.Parallel()

	running := normalize(&gitlab.PipelineEvent{
		User:             &gitlab.EventUser{ID: 10},
		ObjectAttributes: gitlab.PipelineEventObjectAttributes{ID: 500, Status: "running"},
	}, receivedAt)
	succeeded := normalize(&gitlab.PipelineEvent{
		User:             &gitlab.EventUser{ID: 10},
		ObjectAttributes: gitlab.PipelineEventObjectAttributes{ID: 500, Status: "success"},
	}, receivedAt)

	if running[0].DedupKey != succeeded[0].DedupKey {
		t.Errorf("expected every transition of one pipeline to count the run once, got %q and %q",
			running[0].DedupKey, succeeded[0].DedupKey)
	}
}

func TestNormalize_JobIsCountedOncePerBuild(t *testing.T) {
	t.Parallel()

	jobEvent := func(status string) *gitlab.JobEvent {
		return &gitlab.JobEvent{
			User: &gitlab.EventUser{ID: 10, Username: "alice"}, ProjectID: 1,
			BuildID: 900, BuildStatus: status, BuildCreatedAtISO: "2026-03-01T09:00:00Z",
		}
	}

	running := normalize(jobEvent("running"), receivedAt)
	if len(running) != 1 || running[0].Kind != activity.KindJobRun {
		t.Fatalf("expected a job run, got %v", kindsOf(running))
	}

	failed := normalize(jobEvent("failed"), receivedAt)
	if len(failed) != 1 {
		t.Errorf("expected a job's outcome not to be scored separately, got %v", kindsOf(failed))
	}

	if running[0].DedupKey != failed[0].DedupKey {
		t.Errorf("expected every transition of one job to count it once, got %q and %q",
			running[0].DedupKey, failed[0].DedupKey)
	}

	want := time.Date(2026, time.March, 1, 9, 0, 0, 0, time.UTC)
	if !running[0].OccurredAt.Equal(want) {
		t.Errorf("expected the job's creation time %v, got %v", want, running[0].OccurredAt)
	}
}

func TestNormalize_UserlessJobIsDropped(t *testing.T) {
	t.Parallel()

	// Scheduled pipelines and API triggers with a detached token run jobs
	// nobody can be credited for.
	events := normalize(&gitlab.JobEvent{ProjectID: 1, BuildID: 900}, receivedAt)
	if len(events) != 0 {
		t.Errorf("expected a job with no user to yield nothing, got %v", kindsOf(events))
	}
}

func TestNormalize_DeploymentRunAndOutcome(t *testing.T) {
	t.Parallel()

	cases := map[string][]activity.Kind{
		"success":  {activity.KindDeployment, activity.KindDeploymentSucceeded},
		"running":  {activity.KindDeployment},
		"failed":   {activity.KindDeployment},
		"canceled": {activity.KindDeployment},
	}

	for status, want := range cases {
		events := normalize(&gitlab.DeploymentEvent{
			User:    &gitlab.EventUser{ID: 10, Username: "alice"},
			Project: gitlab.DeploymentEventProject{ID: 1}, DeploymentID: 42, Status: status,
			StatusChangedAt: "2026-03-01 09:00:00 UTC",
		}, receivedAt)

		if len(events) != len(want) {
			t.Errorf("status %q: expected %v, got %v", status, want, kindsOf(events))
		}
	}
}

func TestNormalize_DeploymentTransitionsShareTheirKeys(t *testing.T) {
	t.Parallel()

	deployment := func(status string) *gitlab.DeploymentEvent {
		return &gitlab.DeploymentEvent{
			User: &gitlab.EventUser{ID: 10}, Project: gitlab.DeploymentEventProject{ID: 1},
			DeploymentID: 42, Status: status,
		}
	}

	running := normalize(deployment("running"), receivedAt)
	succeeded := normalize(deployment("success"), receivedAt)

	if running[0].DedupKey != succeeded[0].DedupKey {
		t.Errorf("expected every transition of one deployment to count it once, got %q and %q",
			running[0].DedupKey, succeeded[0].DedupKey)
	}
}

func TestNormalize_EmojiAwardCountsAndRevokeDoesNot(t *testing.T) {
	t.Parallel()

	emoji := func(action string) *gitlab.EmojiEvent {
		return &gitlab.EmojiEvent{
			User: gitlab.EventUser{ID: 10, Username: "alice"}, ProjectID: 1,
			ObjectAttributes: gitlab.EmojiEventObjectAttributes{
				ID: 77, Name: "thumbsup", Action: action, CreatedAt: "2026-03-01 09:00:00 UTC",
			},
		}
	}

	awarded := normalize(emoji("award"), receivedAt)
	if len(awarded) != 1 || awarded[0].Kind != activity.KindEmojiAwarded {
		t.Fatalf("expected an awarded reaction to count, got %v", kindsOf(awarded))
	}

	if awarded[0].DedupKey != "emoji:77" {
		t.Errorf("expected the reaction keyed on its own ID, got %q", awarded[0].DedupKey)
	}

	if events := normalize(emoji("revoke"), receivedAt); len(events) != 0 {
		t.Errorf("expected a withdrawn reaction not to take anything back, got %v", kindsOf(events))
	}
}

// TestNormalize_EmojiActionReadFromEventType pins the shape GitLab actually
// delivers, observed on 19.5: the award or revoke is the payload's top-level
// event_type, and object_attributes carries no action at all.
func TestNormalize_EmojiActionReadFromEventType(t *testing.T) {
	t.Parallel()

	emoji := func(eventType string) *gitlab.EmojiEvent {
		return &gitlab.EmojiEvent{
			ObjectKind: "emoji", EventType: eventType,
			User: gitlab.EventUser{ID: 10, Username: "alice"}, ProjectID: 1,
			ObjectAttributes: gitlab.EmojiEventObjectAttributes{
				ID: 78, Name: "heart", AwardableType: "Issue", CreatedAt: "2026-10-29T21:53:36.539Z",
			},
		}
	}

	awarded := normalize(emoji("award"), receivedAt)
	if len(awarded) != 1 || awarded[0].Kind != activity.KindEmojiAwarded {
		t.Fatalf("expected an awarded reaction to count, got %v", kindsOf(awarded))
	}

	if events := normalize(emoji("revoke"), receivedAt); len(events) != 0 {
		t.Errorf("expected a withdrawn reaction not to take anything back, got %v", kindsOf(events))
	}
}

func TestNormalize_WikiPageCreationCountsAndEditsDoNot(t *testing.T) {
	t.Parallel()

	wiki := func(action, slug string) *gitlab.WikiPageEvent {
		return &gitlab.WikiPageEvent{
			User:    &gitlab.EventUser{ID: 10, Username: "alice"},
			Project: gitlab.WikiPageEventProject{PathWithNamespace: "group/project"},
			ObjectAttributes: gitlab.WikiPageEventObjectAttributes{
				Title: "Runbook", Slug: slug, Action: action,
			},
		}
	}

	created := normalize(wiki("create", "runbook"), receivedAt)
	if len(created) != 1 || created[0].Kind != activity.KindWikiPageCreated {
		t.Fatalf("expected a created wiki page to count, got %v", kindsOf(created))
	}

	if created[0].DedupKey != "wiki_page:group/project:runbook" {
		t.Errorf("expected the page keyed on its project and slug, got %q", created[0].DedupKey)
	}

	for _, action := range []string{"update", "delete"} {
		if events := normalize(wiki(action, "runbook"), receivedAt); len(events) != 0 {
			t.Errorf("action %q: expected no activity for want of a stable key, got %v", action, kindsOf(events))
		}
	}

	if events := normalize(wiki("create", ""), receivedAt); len(events) != 0 {
		t.Errorf("expected a slugless page to yield nothing, got %v", kindsOf(events))
	}
}
