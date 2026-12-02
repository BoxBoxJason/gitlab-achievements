//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

func (f *fixture) commit(t *testing.T, user *gitlab.User, branch, path, content string) {
	t.Helper()

	_, _, err := f.gl.Commits.CreateCommit(f.project.ID, &gitlab.CreateCommitOptions{
		Branch:        new(branch),
		CommitMessage: new("Add " + path),
		Actions: []*gitlab.CommitActionOptions{{
			Action: new(gitlab.FileCreate), FilePath: new(path), Content: new(content),
		}},
	}, as(user))
	must(t, err)
}

// diffNote comments on the first line of path in a merge request's diff,
// once GitLab has worked out the diff: right after creation its refs are
// still being computed, and a position needs them.
func (f *fixture) diffNote(t *testing.T, user *gitlab.User, iid int64, path, body string) {
	t.Helper()

	for range 60 {
		mr, _, err := f.gl.MergeRequests.GetMergeRequest(f.project.ID, iid, nil)
		must(t, err)

		refs := mr.DiffRefs
		if refs.HeadSha == "" || refs.BaseSha == "" {
			time.Sleep(2 * time.Second)

			continue
		}

		_, _, err = f.gl.Discussions.CreateMergeRequestDiscussion(f.project.ID, iid, &gitlab.CreateMergeRequestDiscussionOptions{
			Body: new(body),
			Position: &gitlab.PositionOptions{
				PositionType: new("text"),
				BaseSHA:      new(refs.BaseSha), StartSHA: new(refs.StartSha), HeadSHA: new(refs.HeadSha),
				NewPath: new(path), OldPath: new(path), NewLine: new(int64(1)),
			},
		}, as(user))
		must(t, err)

		return
	}

	t.Fatalf("the diff of !%d was never ready to comment on", iid)
}

func (f *fixture) head(t *testing.T, branch string) string {
	t.Helper()

	b, _, err := f.gl.Branches.GetBranch(f.project.ID, branch)
	must(t, err)

	return b.Commit.ID
}

// merge merges a merge request once GitLab has worked out that it can be:
// right after creation the mergeability check is still pending, and an
// accept then is refused.
func (f *fixture) merge(t *testing.T, user *gitlab.User, iid int64) {
	t.Helper()

	var lastErr error

	for range 60 {
		_, _, lastErr = f.gl.MergeRequests.AcceptMergeRequest(f.project.ID, iid, nil, as(user))
		if lastErr == nil {
			return
		}

		time.Sleep(2 * time.Second)
	}

	t.Fatalf("merge of !%d never went through: %v", iid, lastErr)
}

// runPipelines adds CI configuration, pushes twice more, and acts as a
// runner through its API for the three resulting pipelines: the first
// passes, the second fails, and the third passes again. Each pipeline
// finishes before the next push.
func (f *fixture) runPipelines(t *testing.T, user *gitlab.User) {
	t.Helper()

	runner, _, err := f.gl.Users.CreateUserRunner(&gitlab.CreateUserRunnerOptions{
		RunnerType: new("project_type"), ProjectID: new(f.project.ID), RunUntagged: new(true),
	})
	must(t, err)

	pushes := []func(){
		func() { f.commit(t, user, "main", ".gitlab-ci.yml", "test:\n  script: [\"true\"]\n") },
		func() { f.commit(t, user, "main", "c.txt", "second pipeline") },
		func() { f.commit(t, user, "main", "d.txt", "third pipeline") },
	}

	for i, state := range []string{"success", "failed", "success"} {
		pushes[i]()

		job := f.requestJob(t, runner.Token)

		body := map[string]any{"token": job.Token, "state": state}
		if state == "failed" {
			body["failure_reason"] = "script_failure"
		}

		status := f.runnerAPI(t, http.MethodPut, fmt.Sprintf("/api/v4/jobs/%d", job.ID), body, nil)
		if status != http.StatusOK {
			t.Fatalf("finishing job %d (%d of %d) as %s: HTTP %d", job.ID, i+1, len(pushes), state, status)
		}
	}
}

// runnerJob is a CI job handed to a runner.
type runnerJob struct {
	Token string `json:"token"`
	ID    int64  `json:"id"`
}

// requestJob asks for the next pending job the way a runner would, waiting
// for GitLab to have queued one.
func (f *fixture) requestJob(t *testing.T, runnerToken string) runnerJob {
	t.Helper()

	body := map[string]any{
		"token": runnerToken,
		"info":  map[string]any{"name": "e2e", "version": "18.0.0", "executor": "shell", "features": map[string]any{}},
	}

	for range 90 {
		var job runnerJob

		status := f.runnerAPI(t, http.MethodPost, "/api/v4/jobs/request", body, &job)
		if status == http.StatusCreated {
			return job
		}

		time.Sleep(2 * time.Second)
	}

	t.Fatal("no CI job was ever handed to the runner")

	return runnerJob{}
}

func (f *fixture) runnerAPI(t *testing.T, method, path string, body, out any) int {
	t.Helper()

	payload, err := json.Marshal(body)
	must(t, err)

	req, err := http.NewRequestWithContext(t.Context(), method, strings.TrimSuffix(f.gitlabURL, "/")+path, bytes.NewReader(payload))
	must(t, err)

	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	must(t, err)

	defer func() {
		must(t, resp.Body.Close())
	}()

	// A 204, such as /jobs/request with no job queued yet, has no body.
	if out != nil && resp.StatusCode < http.StatusMultipleChoices && resp.StatusCode != http.StatusNoContent {
		must(t, json.NewDecoder(resp.Body).Decode(out))
	}

	return resp.StatusCode
}

func must(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}
