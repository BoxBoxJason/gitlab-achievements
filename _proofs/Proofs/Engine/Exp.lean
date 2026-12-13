/-!
# Stored EXP totals

Models `persistExp`, `evaluate`, `repairExpTotals` and `RemoveAchievements`
(`internal/engine/exp.go`, `evaluate.go`, `internal/bootstrap/bootstrap.go`,
`achievements_cleanup.go`) for one user. Tier `i` pays `reward i`.
-/
namespace Proofs.Engine.Exp

structure State where
  held : List Nat
  stored : Nat
  reward : Nat → Nat

def earned (s : State) : Nat := (s.held.map s.reward).sum

/-- The stored total is the sum of the held tiers' rewards. -/
def Accurate (s : State) : Prop := s.stored = earned s

/-- `evaluate`: the total is persisted when, and only when, something was awarded. -/
def award (s : State) (new : List Nat) : State :=
  let s' := { s with held := s.held ++ new }
  if new = [] then s' else { s' with stored := earned s' }

/-- **ENG-EXP-1.** Awarding keeps the stored total accurate. -/
theorem award_accurate (s new) (h : Accurate s) : Accurate (award s new) := by
  unfold award; split
  · rename_i e; subst e; simpa [Accurate, earned] using h
  · rfl

/-- **ENG-EXP-2.** `persistExp` restores accuracy from any state. -/
def recompute (s : State) : State := { s with stored := earned s }

theorem recompute_accurate (s) : Accurate (recompute s) := rfl

/-- One definition-sync pass: rewrite rewards, then recompute only if a row changed. -/
def sync (catalog : Nat → Nat) (changed : Bool) (s : State) : State :=
  let s' := { s with reward := catalog }
  if changed then recompute s' else s'

/-- **ENG-EXP-3.** A pass that reports the change it made leaves totals accurate. -/
theorem sync_accurate (catalog s) : Accurate (sync catalog true s) := rfl

/--
`forget`: one transaction deleting the awards of tier `d` and recomputing the
holder's total.
-/
def forget (s : State) (d : Nat) : State :=
  if d ∈ s.held then recompute { s with held := s.held.filter (· ≠ d) } else s

/-- **ENG-EXP-5.** Removing an achievement keeps the stored total accurate. -/
theorem removal_accurate (s d) (h : Accurate s) : Accurate (forget s d) := by
  unfold forget; split
  · exact recompute_accurate _
  · exact h

end Proofs.Engine.Exp
