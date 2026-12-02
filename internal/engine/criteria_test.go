package engine

import (
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
)

// TestKindCriteria_EveryCatalogCriteriaHasAProducer checks that every catalog
// criteria is advanced by an activity kind or derived from an activity set.
func TestKindCriteria_EveryCatalogCriteriaHasAProducer(t *testing.T) {
	t.Parallel()

	produced := make(map[string]bool)

	for _, criteria := range kindCriteria {
		for _, criteriaKey := range criteria {
			produced[criteriaKey] = true
		}
	}

	for _, criteriaKey := range dayCriteria {
		produced[criteriaKey] = true
	}

	produced[catalog.CriteriaProjectsContributed] = true

	for _, entry := range catalog.V1() {
		if !produced[entry.CriteriaKey] {
			t.Errorf("catalog criteria %q is awarded by nothing: no activity kind advances it", entry.CriteriaKey)
		}
	}
}

// TestKindCriteria_EveryMappedCriteriaIsInTheCatalog checks that every
// criteria the engine advances exists in the catalog.
func TestKindCriteria_EveryMappedCriteriaIsInTheCatalog(t *testing.T) {
	t.Parallel()

	inCatalog := make(map[string]bool)
	for _, entry := range catalog.V1() {
		inCatalog[entry.CriteriaKey] = true
	}

	for kind, criteria := range kindCriteria {
		for _, criteriaKey := range criteria {
			if !inCatalog[criteriaKey] {
				t.Errorf("activity kind %q advances %q, which no achievement is earned off", kind, criteriaKey)
			}
		}
	}
}
