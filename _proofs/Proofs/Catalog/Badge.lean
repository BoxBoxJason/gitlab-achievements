/-!
# Tier markers

Models `tierMarker` and the placement in `drawTierMarker`
(`internal/catalog/badge.go`).
-/
namespace Proofs.Catalog.Badge

/-- `(band, pips)` for a tier. -/
def marker (tier : Nat) : Nat × Nat :=
  let index := max tier 1 - 1
  let band := min (index / 3) 3
  (band, index - band * 3 + 1)

/-- **CAT-BADGE-1.** Tiers up to `MaxBadgedTier` = 12 have distinct markers, covering all 11. -/
theorem markers_distinct : ((List.range 12).map fun i => marker (i + 1)).Nodup := by decide

/-- **CAT-BADGE-2.** Those markers have 1 to 3 pips and stay on the 32-wide art grid. -/
theorem markers_fit : ∀ i < 12, 1 ≤ (marker (i + 1)).2 ∧ (marker (i + 1)).2 ≤ 3 ∧
    (marker (i + 1)).2 * 5 + 1 ≤ 32 := by decide

end Proofs.Catalog.Badge
