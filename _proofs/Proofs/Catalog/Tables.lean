import Proofs.Catalog.Data

/-!
# Catalog tables

Checked by evaluation over `Data.lean`, which is generated from
`internal/catalog` and `internal/engine`.
-/
namespace Proofs.Catalog.Tables
open Proofs.Catalog.Data

set_option maxRecDepth 100000

/-- **CAT-1.** 30 criteria, each with its own key and a ladder of 11 tiers. -/
theorem shape :
    criteria.length = 30 ∧ criteria.Nodup ∧ ladders.length = 30 ∧
    ∀ l ∈ ladders, l.map Entry.tier = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11] := by decide

/-- **CAT-2.** Each ladder belongs to one criteria, in the criteria's order, so (criteria, tier) is unique. -/
theorem ladders_match :
    ladders.map (fun l => (l.map Entry.criteria).eraseDups) = criteria.map (fun c => [c]) := by decide

/-- **CAT-3.** Within a ladder, thresholds and rewards strictly increase from at least 1. -/
theorem strictly_increasing :
    ∀ l ∈ ladders,
      (l.map Entry.threshold).Pairwise (· < ·) ∧ (l.map Entry.exp).Pairwise (· < ·) ∧
      ∀ e ∈ l, 0 < e.threshold ∧ 0 < e.exp := by decide

/-- **CAT-4.** Thresholds and rewards fit in `int64`, as does every user's total. -/
theorem no_overflow :
    (ladders.map fun l => (l.map Entry.exp).sum).sum < 2 ^ 63 ∧
    ∀ l ∈ ladders, ∀ e ∈ l, e.threshold < 2 ^ 63 := by decide

set_option maxHeartbeats 2000000 in
/-- **CAT-5.** No two of the 330 achievements share a name, as GitLab requires in a namespace. -/
theorem names_unique : (ladders.flatMap fun l => l.map Entry.name).Nodup := by decide

/-- **CAT-6.** The engine feeds only catalog criteria, and every criteria is fed by some activity. -/
theorem criteria_fed :
    (∀ row ∈ fed, row.2 ≠ [] ∧ ∀ c ∈ row.2, c ∈ criteria) ∧
    ∀ c ∈ criteria, ∃ row ∈ fed, c ∈ row.2 := by decide

/--
**CAT-7.** Every kind counts as presence on its day except
`merge_request_landed`, whose actor was not active when it happened.
-/
theorem only_landing_is_absent :
    ∀ row ∈ fed, ("active_days" ∈ row.2 ↔ row.1 ≠ "merge_request_landed") := by decide

end Proofs.Catalog.Tables
