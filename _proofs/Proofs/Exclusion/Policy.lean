/-!
# Exclusion

Models `Decide`, `Check`/`record` and `setOptOut` (`internal/exclusion`).
-/
namespace Proofs.Exclusion.Policy

inductive Reason | included | bot | configured | optedOut
  deriving DecidableEq

def decide' (optedOut configured bot : Bool) : Reason :=
  if optedOut then .optedOut else if configured then .configured
  else if bot then .bot else .included

/-- **EXCL-1.** Opting out wins over any other reason, and only nothing at all includes. -/
theorem precedence (o c b : Bool) :
    (o = true → decide' o c b = .optedOut) ∧
    (decide' o c b = .included ↔ o = false ∧ c = false ∧ b = false) := by
  cases o <;> cases c <;> cases b <;> simp [decide']

structure Row where
  optedOut : Bool
  reason : Reason

/-- An opted-out row says so. -/
def Coherent (r : Option Row) : Prop := ∀ x, r = some x → x.optedOut = true → x.reason = .optedOut

/-- `setOptOut`: one transaction. -/
def setOptOut (_ : Option Row) (value : Bool) : Option Row :=
  some ⟨value, decide' value false false⟩

/-- `setReason`: writes only while the row's opt-out matches the decision. -/
def setReason (r : Row) (computed : Reason) : Row :=
  if r.optedOut = decide (computed = .optedOut) then { r with reason := computed } else r

/--
`record`: `loaded` is the row as `Check` read it, `current` the row now.
A row read as absent is re-read by `FirstOrCreate`; `looked` says GitLab was asked.
-/
def record (loaded current : Option Row) (computed : Reason) (looked : Bool) : Option Row :=
  match loaded with
  | some l => if l.reason = computed then current else current.map (setReason · computed)
  | none =>
    if computed = .included ∧ looked = false then current else
    match current with
    | none => some ⟨false, computed⟩
    | some r => some (setReason r computed)

theorem setReason_coherent (r : Row) (computed : Reason) (h : r.optedOut = true → r.reason = .optedOut) :
    (setReason r computed).optedOut = true → (setReason r computed).reason = .optedOut := by
  obtain ⟨o, x⟩ := r
  unfold setReason
  cases o <;> cases computed <;> simp_all

/-- **EXCL-2.** Opting out or back in leaves the row coherent. -/
theorem optOut_coherent (r : Option Row) (value : Bool) : Coherent (setOptOut r value) := by
  intro x hx ho
  cases hx
  simp only at ho
  subst ho; rfl

/--
**EXCL-3.** A check never overwrites an opt-out, whatever it read, decided, or
raced against.
-/
theorem record_coherent (loaded current : Option Row) (computed : Reason) (looked : Bool)
    (h : Coherent current) :
    Coherent (record loaded current computed looked) := by
  have set : Coherent (current.map (setReason · computed)) := by
    intro x hx ho
    cases current with
    | none => simp at hx
    | some r =>
      cases hx
      exact setReason_coherent r computed (h r rfl) ho
  cases loaded with
  | some l =>
    simp only [record]; split
    · exact h
    · exact set
  | none =>
    simp only [record]; split
    · exact h
    cases current with
    | some r => exact set
    | none =>
      intro x hx ho
      cases hx
      simp at ho

end Proofs.Exclusion.Policy
