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

/-- One definition-sync pass: rewrite rewards, then recompute. -/
def sync (catalog : Nat → Nat) (s : State) : State := recompute { s with reward := catalog }

/-- **ENG-EXP-3.** A completed pass leaves totals accurate. -/
theorem sync_accurate (catalog s) : Accurate (sync catalog s) := rfl

/--
**ENG-EXP-4.** A pass that saves new rewards and stops before recomputing is
repaired by the next one, although that one changes no reward.
-/
theorem interrupted_sync_repaired (s : State) (catalog : Nat → Nat) :
    Accurate (sync catalog { s with reward := catalog }) := rfl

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
