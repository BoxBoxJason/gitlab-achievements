//proof:target internal/webhook

package webhook

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/activity"
	"github.com/boxboxjason/gitlab-achievements/internal/eventsapi"
)

// dedupFamilies is `families` of the model.
var dedupFamilies = []string{
	"push", "tag_push", "release", "merge_request", "discussion", "issue", "vulnerability",
	"milestone", "note", "pipeline", "job", "deployment", "emoji", "wiki_page",
}

// dedupKeys maps each key seen to the activity it was built for.
type dedupKeys map[string]string

// add records the activities, failing on a key already built for another activity.
func (k dedupKeys) add(t *testing.T, identity string, events []activity.Event) {
	t.Helper()

	for _, event := range events {
		family, _, _ := strings.Cut(event.DedupKey, ":")
		if !slices.Contains(dedupFamilies, family) {
			t.Fatalf("%q has family %q, not in the model's families", event.DedupKey, family)
		}

		who := identity + "/" + string(event.Kind)
		if previous, ok := k[event.DedupKey]; ok && previous != who {
			t.Fatalf("%q is the key of both %s and %s", event.DedupKey, previous, who)
		}

		k[event.DedupKey] = who
	}
}

// TestProofDedupKeys checks KEY-1, KEY-2, KEY-7 and KEY-10 on the keys of
// random pushes, tag pushes, issues and vulnerabilities; KEY-3 and KEY-4,
// the webhook and Events API keys of a push agree; KEY-8 and KEY-9, a
// vulnerability's key is its URL's ID whatever the path.
func TestProofDedupKeys(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(15, 16))
	at := time.Date(2024, time.May, 3, 10, 0, 0, 0, time.UTC)
	branches := []string{"main", "refs/x", "refs/heads/y", "a/b", "feature-1", "heads/main", "tags/v1", "v1.0"}
	shas := []string{nullSHA, "aaaaaaa", "bbbbbbb", "ccccccc"}
	keys := dedupKeys{}

	if len(slices.Compact(slices.Sorted(slices.Values(dedupFamilies)))) != len(dedupFamilies) {
		t.Fatal("families repeat")
	}

	for range 2000 {
		project := 1 + random.Int64N(3)
		short := branches[random.IntN(len(branches))]
		before, after := shas[random.IntN(len(shas))], shas[random.IntN(len(shas))]
		tag := random.IntN(2) == 0

		var live []activity.Event

		prefix, refType := "refs/heads/", "branch"
		if tag {
			prefix, refType = "refs/tags/", "tag"
			live = normalize(&gitlab.TagEvent{ProjectID: project, UserID: 10, Ref: prefix + short, Before: before, After: after}, at)
		} else {
			live = normalize(&gitlab.PushEvent{ProjectID: project, UserID: 10, Ref: prefix + short, Before: before, After: after, TotalCommitsCount: 1}, at)
		}

		keys.add(t, fmt.Sprintf("%s push %d %s %s", refType, project, short, after), live)

		commitTo := after
		if after == nullSHA {
			commitTo = ""
		}

		historical := eventsapi.NormalizeProjectEvent(&gitlab.ProjectEvent{
			ID: 1, ProjectID: project, AuthorID: 10, ActionName: "pushed to",
			PushData: gitlab.ProjectEventPushData{Action: "pushed", RefType: refType, Ref: short, CommitFrom: before, CommitTo: commitTo, CommitCount: 1},
		})

		for _, event := range historical {
			if event.Kind != activity.KindPush {
				continue
			}

			index := slices.IndexFunc(live, func(e activity.Event) bool { return e.Kind == activity.KindPush })
			if index < 0 || live[index].DedupKey != event.DedupKey {
				t.Fatalf("%s %q to %s: the Events API keys it %q, the webhook %v", refType, short, after, event.DedupKey, live)
			}
		}

		issue := 1 + random.Int64N(50)
		action := []string{"open", "close"}[random.IntN(2)]
		kind := []string{"issue", "incident"}[random.IntN(2)]
		keys.add(t, fmt.Sprintf("issue %d %s", issue, action), normalize(&gitlab.IssueEvent{
			User:             &gitlab.EventUser{ID: 10},
			ObjectAttributes: gitlab.IssueEventObjectAttributes{ID: issue, Action: action, Type: kind},
		}, at))

		id := 1 + random.Int64N(1_000_000)
		path := strings.Repeat("/group"+strconv.Itoa(random.IntN(9)), 1+random.IntN(3)) + "/-/security/vulnerabilities"

		parsed, ok := vulnerabilityID("https://gitlab.example" + path + "/" + strconv.FormatInt(id, 10))
		if !ok || parsed != id {
			t.Fatalf("vulnerability %d under %q read as %d, %v", id, path, parsed, ok)
		}

		vulnerability := &gitlab.VulnerabilityEvent{}
		vulnerability.ObjectAttributes.State = "resolved"
		vulnerability.ObjectAttributes.ResolvedByID = 10
		vulnerability.ObjectAttributes.URL = "https://gitlab.example" + path + "/" + strconv.FormatInt(id, 10)
		keys.add(t, fmt.Sprintf("vulnerability %d", id), normalize(vulnerability, at))
	}
}
