/-!
# Resolved discussions

Models `lastResolvedNote` (`internal/webhook/normalize_notes.go`).
-/
namespace Proofs.Webhook.Discussions

structure Note where
  resolvable : Bool
  resolved : Bool
  resolver : Nat
  resolvedAt : Nat

def open' (n : Note) : Bool := n.resolvable && (!n.resolved || n.resolver == 0)

def later (last : Option Note) (n : Note) : Option Note :=
  if !n.resolvable then last else
  match last with
  | none => some n
  | some l => if l.resolvedAt < n.resolvedAt then some n else some l

def lastResolved (notes : List Note) : Option Note :=
  if notes.any open' then none else notes.foldl later none

theorem foldl_later (notes : List Note) :
    ∀ acc r, notes.foldl later acc = some r →
      (acc = some r ∨ (r ∈ notes ∧ r.resolvable)) ∧
      (∀ a, acc = some a → a.resolvedAt ≤ r.resolvedAt) ∧
      ∀ n ∈ notes, n.resolvable → n.resolvedAt ≤ r.resolvedAt := by
  induction notes with
  | nil =>
    intro acc r h
    simp only [List.foldl_nil] at h
    exact ⟨Or.inl h, fun a ha => by rw [ha] at h; cases h; exact Nat.le_refl _, by simp⟩
  | cons x xs ih =>
    intro acc r h
    obtain ⟨h1, h2, h3⟩ := ih (later acc x) r h
    by_cases hx : x.resolvable
    case neg =>
      have e : later acc x = acc := by simp [later, hx]
      rw [e] at h1 h2
      refine ⟨h1.imp id fun h => ⟨List.mem_cons_of_mem _ h.1, h.2⟩, h2, fun n hn hr => ?_⟩
      rcases List.mem_cons.1 hn with e | hn
      · subst e; exact absurd hr hx
      · exact h3 n hn hr
    have step : ∃ w, later acc x = some w ∧ x.resolvedAt ≤ w.resolvedAt ∧
        (w = x ∨ acc = some w) ∧ ∀ a, acc = some a → a.resolvedAt ≤ w.resolvedAt := by
      cases acc with
      | none => exact ⟨x, by simp [later, hx], Nat.le_refl _, Or.inl rfl, by simp⟩
      | some l =>
        by_cases lt : l.resolvedAt < x.resolvedAt
        · exact ⟨x, by simp [later, hx, lt], Nat.le_refl _, Or.inl rfl,
            fun a ha => by cases ha; omega⟩
        · exact ⟨l, by simp [later, hx, lt], by omega, Or.inr rfl,
            fun a ha => by cases ha; exact Nat.le_refl _⟩
    obtain ⟨w, e, xw, from', ge⟩ := step
    have wr := h2 w e
    refine ⟨?_, fun a ha => Nat.le_trans (ge a ha) wr, fun n hn hr => ?_⟩
    · rcases h1 with h1 | h1
      · rw [e] at h1; cases h1
        rcases from' with f | f
        · subst f; exact Or.inr ⟨List.mem_cons_self, hx⟩
        · exact Or.inl f
      · exact Or.inr ⟨List.mem_cons_of_mem _ h1.1, h1.2⟩
    · rcases List.mem_cons.1 hn with e | hn
      · subst e; exact Nat.le_trans xw wr
      · exact h3 n hn hr

/--
**HOOK-DISC-1.** A discussion counts only when every resolvable note is
resolved by someone, and it is credited to the note resolved last.
-/
theorem last_resolved_spec (notes r) (h : lastResolved notes = some r) :
    r ∈ notes ∧ r.resolvable ∧ (∀ n ∈ notes, open' n = false) ∧
    ∀ n ∈ notes, n.resolvable → n.resolvedAt ≤ r.resolvedAt := by
  unfold lastResolved at h
  split at h
  · cases h
  rename_i no
  obtain ⟨h1, _, h3⟩ := foldl_later notes none r h
  rcases h1 with h1 | h1
  · cases h1
  refine ⟨h1.1, h1.2, fun n hn => ?_, h3⟩
  cases hn' : open' n
  · rfl
  · exact absurd (List.any_eq_true.2 ⟨n, hn, hn'⟩) no

end Proofs.Webhook.Discussions
