/-!
# Deleting an achievement definition

Models `forget` (`internal/bootstrap/achievements_cleanup.go`) and the
`OnDelete:CASCADE` constraint of `db.Award`. `enforced` says whether the
database checks foreign keys; the app's SQLite settings leave it off.
-/
namespace Proofs.Db.Cascade

/-- Awards are the definition IDs they point at. -/
def cascade (enforced : Bool) (awards : List Nat) (definition : Nat) : List Nat :=
  if enforced then awards.filter (· ≠ definition) else awards

/-- `forget`: one transaction deleting the awards, then the definition. -/
def forget (enforced : Bool) (awards : List Nat) (definition : Nat) : List Nat :=
  cascade enforced (awards.filter (· ≠ definition)) definition

/-- **DB-CASCADE-1.** No award outlives its definition, with or without enforcement. -/
theorem no_orphan (enforced awards d) : d ∉ forget enforced awards d := by
  cases enforced <;> simp [forget, cascade]

/-- **DB-CASCADE-2.** Every other award is kept. -/
theorem others_kept (enforced awards d a) (h : a ∈ awards) (ne : a ≠ d) : a ∈ forget enforced awards d := by
  cases enforced <;> simp [forget, cascade, h, ne]

end Proofs.Db.Cascade
