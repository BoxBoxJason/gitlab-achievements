package catalog_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
)

func TestV1_NoDuplicateCriteriaTier(t *testing.T) {
	t.Parallel()

	seen := make(map[string]bool)

	for _, e := range catalog.V1() {
		key := fmt.Sprintf("%s/%d", e.CriteriaKey, e.Tier)
		if seen[key] {
			t.Errorf("duplicate catalog entry for criteria %q tier %d", e.CriteriaKey, e.Tier)
		}

		seen[key] = true
	}
}

func TestV1_EntriesAreWellFormed(t *testing.T) {
	t.Parallel()

	for _, e := range catalog.V1() {
		if e.CriteriaKey == "" {
			t.Errorf("entry %+v has an empty CriteriaKey", e)
		}

		if e.Name == "" {
			t.Errorf("entry %+v has an empty Name", e)
		}

		if e.Tier < 1 {
			t.Errorf("entry %+v has a non-positive Tier", e)
		}

		if e.Threshold < 1 {
			t.Errorf("entry %+v has a non-positive Threshold", e)
		}

		// A tier worth nothing would be invisible in the only progression
		// this app keeps, since GitLab shows no EXP of its own.
		if e.Exp < 1 {
			t.Errorf("entry %+v has a non-positive Exp", e)
		}
	}
}

func TestV1_ExpRisesWithTier(t *testing.T) {
	t.Parallel()

	previous := make(map[string]catalog.Entry)

	for _, entry := range catalog.V1() {
		earlier, seen := previous[entry.CriteriaKey]

		if seen && entry.Tier > earlier.Tier && entry.Exp <= earlier.Exp {
			t.Errorf("criteria %q tier %d is worth %d EXP, no more than tier %d's %d",
				entry.CriteriaKey, entry.Tier, entry.Exp, earlier.Tier, earlier.Exp)
		}

		if !seen || entry.Tier > earlier.Tier {
			previous[entry.CriteriaKey] = entry
		}
	}
}

func TestV1_TheSameTierIsWorthTheSameEverywhere(t *testing.T) {
	t.Parallel()

	byTier := make(map[int64]catalog.Entry)

	for _, entry := range catalog.V1() {
		reference, seen := byTier[entry.Tier]
		if !seen {
			byTier[entry.Tier] = entry

			continue
		}

		if entry.Exp != reference.Exp {
			t.Errorf("tier %d is worth %d EXP for %q but %d for %q",
				entry.Tier, entry.Exp, entry.CriteriaKey, reference.Exp, reference.CriteriaKey)
		}
	}
}

func TestV1_CoversEveryCriteria(t *testing.T) {
	t.Parallel()

	criteria := []string{
		catalog.CriteriaCommits,
		catalog.CriteriaPushes,
		catalog.CriteriaBranchesCreated,
		catalog.CriteriaTagsCreated,
		catalog.CriteriaReleasesPublished,
		catalog.CriteriaMergeRequestsOpened,
		catalog.CriteriaMergeRequestsMerged,
		catalog.CriteriaMergeRequestsLanded,
		catalog.CriteriaMergeRequestsApproved,
		catalog.CriteriaMergeRequestsClosed,
		catalog.CriteriaMergeRequestsMergedFast,
		catalog.CriteriaComments,
		catalog.CriteriaReviewComments,
		catalog.CriteriaDiscussionsResolved,
		catalog.CriteriaIssuesOpened,
		catalog.CriteriaIssuesClosed,
		catalog.CriteriaIncidentsClosed,
		catalog.CriteriaVulnerabilitiesResolved,
		catalog.CriteriaMilestonesClosed,
		catalog.CriteriaPipelinesRun,
		catalog.CriteriaPipelinesSucceeded,
		catalog.CriteriaPipelinesFailed,
		catalog.CriteriaPipelinesFixed,
		catalog.CriteriaJobsRun,
		catalog.CriteriaDeployments,
		catalog.CriteriaDeploymentsSucceeded,
		catalog.CriteriaEmojiAwarded,
		catalog.CriteriaWikiPagesCreated,
		catalog.CriteriaProjectsContributed,
		catalog.CriteriaActiveDays,
		catalog.CriteriaActivityStreak,
		catalog.CriteriaNightOwlDays,
		catalog.CriteriaEarlyBirdDays,
	}

	tiers := make(map[string]int)
	for _, entry := range catalog.V1() {
		tiers[entry.CriteriaKey]++
	}

	for _, criteriaKey := range criteria {
		if tiers[criteriaKey] == 0 {
			t.Errorf("criteria %q has no achievements", criteriaKey)
		}
	}

	if len(tiers) != len(criteria) {
		t.Errorf("expected exactly %d criteria in the catalog, got %d", len(criteria), len(tiers))
	}
}

func TestV1_ThresholdsRiseWithTier(t *testing.T) {
	t.Parallel()

	highest := make(map[string]int64)
	thresholds := make(map[string]int64)

	for _, entry := range catalog.V1() {
		if entry.Tier > highest[entry.CriteriaKey] {
			highest[entry.CriteriaKey] = entry.Tier
			thresholds[entry.CriteriaKey] = entry.Threshold

			continue
		}

		if entry.Tier == highest[entry.CriteriaKey] {
			t.Errorf("criteria %q has two tier %d entries", entry.CriteriaKey, entry.Tier)
		}
	}

	for _, entry := range catalog.V1() {
		if entry.Tier < highest[entry.CriteriaKey] && entry.Threshold >= thresholds[entry.CriteriaKey] {
			t.Errorf("criteria %q tier %d asks for %d, at or above its top tier's %d",
				entry.CriteriaKey, entry.Tier, entry.Threshold, thresholds[entry.CriteriaKey])
		}
	}
}

func TestV1_NamesAreUniqueAndTiered(t *testing.T) {
	t.Parallel()

	seen := make(map[string]bool)

	for _, entry := range catalog.V1() {
		if seen[entry.Name] {
			t.Errorf("duplicate achievement name %q", entry.Name)
		}

		seen[entry.Name] = true

		if entry.Description == "" {
			t.Errorf("achievement %q has no description", entry.Name)
		}

		// The plural wording reads "Author 1 commits." at a threshold of 1.
		if strings.Contains(entry.Description, " 1 ") {
			t.Errorf("achievement %q reads %q; its template needs a First", entry.Name, entry.Description)
		}
	}
}

func TestV1_AvatarsResolve(t *testing.T) {
	t.Parallel()

	for _, entry := range catalog.V1() {
		if !entry.HasAvatar() {
			continue
		}

		if _, err := entry.Avatar(); err != nil {
			t.Errorf("achievement %q: %v", entry.Name, err)
		}
	}
}

func TestV1_TiersAreNumberedFromOne(t *testing.T) {
	t.Parallel()

	firstTiers := make(map[string]bool)

	for _, entry := range catalog.V1() {
		if entry.Tier == 1 {
			firstTiers[entry.CriteriaKey] = true

			if !strings.HasSuffix(entry.Name, " I") {
				t.Errorf("expected the first tier of %q to be numbered I, got %q", entry.CriteriaKey, entry.Name)
			}
		}
	}

	for _, entry := range catalog.V1() {
		if !firstTiers[entry.CriteriaKey] {
			t.Errorf("criteria %q has no tier I", entry.CriteriaKey)
		}
	}
}

func TestAllCriteria_EveryCriteriaHasACategoryAndATitle(t *testing.T) {
	t.Parallel()

	known := map[string]bool{
		catalog.CategoryGit: true, catalog.CategoryMergeRequests: true, catalog.CategoryIssues: true,
		catalog.CategoryCICD: true, catalog.CategoryCollaboration: true, catalog.CategoryEngagement: true,
	}

	criteria := catalog.AllCriteria()
	if len(criteria) != 33 {
		t.Fatalf("expected 33 criteria, got %d", len(criteria))
	}

	for _, entry := range criteria {
		if !known[entry.Category] {
			t.Errorf("criteria %q has unknown category %q", entry.Key, entry.Category)
		}

		if entry.Title == "" || strings.Contains(entry.Title, "%") {
			t.Errorf("criteria %q has a malformed title %q", entry.Key, entry.Title)
		}
	}
}
