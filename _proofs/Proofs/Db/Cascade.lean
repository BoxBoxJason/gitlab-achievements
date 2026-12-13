/-!
# Deleting an achievement definition

Models the `OnDelete:CASCADE` constraint of `db.Award` (`internal/db/models.go`)
under `forget` (`internal/bootstrap/achievements_cleanup.go`). `enforced` says
whether the database checks foreign keys; the app's SQLite settings leave it off.
-/
namespace Proofs.Db.Cascade

/-- Awards are the definition IDs they point at. -/
def delete (enforced : Bool) (awards : List Nat) (definition : Nat) : List Nat :=
  if enforced then awards.filter (· ≠ definition) else awards

/-- **DB-CASCADE-2.** With foreign keys enforced, no award outlives its definition. -/
theorem cascades (awards d) : d ∉ delete true awards d := by simp [delete]

end Proofs.Db.Cascade
