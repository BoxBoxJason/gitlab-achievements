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

/--
`record`: `loaded` is the row as `Check` read it, `current` the row now.
A row read as absent is re-read by `FirstOrCreate`; `looked` says GitLab was asked.
-/
def record (loaded current : Option Row) (computed : Reason) (looked : Bool) : Option Row :=
  match loaded with
  | some l => if l.reason = computed then current else current.map fun r => { r with reason := computed }
  | none =>
    if computed = .included ∧ looked = false then current else
    match current with
    | none => some ⟨false, computed⟩
    | some r => some { r with reason := computed }

/-- **EXCL-2.** Without a concurrent change, opting out and checking keep rows coherent. -/
theorem serial_coherent (r : Option Row) (h : Coherent r) (value : Bool) (c b looked : Bool) :
    Coherent (setOptOut r value) ∧
    Coherent (record r r (decide' (r.elim false (·.optedOut)) c b) looked) := by
  constructor
  · intro x hx ho
    cases hx
    simp only at ho
    subst ho; rfl
  intro x hx ho
  cases r with
  | none =>
    revert hx
    simp only [record, Option.elim]
    cases c <;> cases b <;> cases looked <;> simp [decide'] <;> intro e <;> subst e <;> simp at ho
  | some l =>
    obtain ⟨lo, lr⟩ := l
    have coherent : lo = true → lr = .optedOut := h ⟨lo, lr⟩ rfl
    revert hx
    simp only [record, Option.elim]
    cases lo
    · cases c <;> cases b <;> cases lr <;> simp [decide'] <;> intro e <;> subst e <;> simp at ho
    · rw [coherent rfl]; simp [decide']; intro e; subst e; rfl

end Proofs.Exclusion.Policy
