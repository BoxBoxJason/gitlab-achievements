//proof:target internal/catalog

package catalog

import (
	"slices"
	"testing"
)

// TestProofBadge checks that tierMarker is the model's marker for tiers 0 to
// 30 and that MaxBadgedTier is the model's 12, so CAT-BADGE-1 and CAT-BADGE-2
// hold of the code: markers up to MaxBadgedTier are distinct, with 1 to 3
// pips that drawTierMarker places on the art grid.
func TestProofBadge(t *testing.T) {
	t.Parallel()

	if MaxBadgedTier != 12 || pipsPerBand != 3 || pipSize-1 != 5 || artGrid != 32 {
		t.Fatalf("MaxBadgedTier %d, pipsPerBand %d, pip step %d, art grid %d differ from the model", MaxBadgedTier, pipsPerBand, pipSize-1, artGrid)
	}

	seen := map[[2]int]bool{}

	for tier := range int64(31) {
		index := int(max(tier, 1) - 1)
		band := min(index/3, 3)
		pips := index - band*3 + 1

		mark := tierMarker(tier)

		got := slices.Index(tierBands[:], mark.band)
		if got != band || mark.pips != pips {
			t.Fatalf("tier %d: band %d with %d pips, the model has band %d with %d", tier, got, mark.pips, band, pips)
		}

		if tier < 1 || tier > MaxBadgedTier {
			continue
		}

		if seen[[2]int{band, pips}] {
			t.Fatalf("tier %d repeats the marker of a lower tier", tier)
		}

		seen[[2]int{band, pips}] = true

		if pips < 1 || pips > 3 || artGrid-(pips*(pipSize-1)+1) < 0 {
			t.Fatalf("tier %d: %d pips do not fit the art", tier, pips)
		}
	}
}
