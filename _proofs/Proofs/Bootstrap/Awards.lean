/-!
# Award delivery

Models `reconcileUserAwards`, `topTiers`, `deliverAward`, `supersedeAward` and
`transitionAward` (`internal/bootstrap/awards.go`, `awards_record.go`) for one
user, with GitLab calls succeeding, its listing accurate and no concurrent pass.
-/
namespace Proofs.Bootstrap.Awards

structure Award where
  criteria : String
  tier : Nat
  deriving DecidableEq

def topTier (awards : List Award) (c : String) : Nat :=
  awards.foldl (fun top a => if a.criteria = c then max top a.tier else top) 0

theorem topTier_ge (c) (l : List Award) : ∀ t,
    t ≤ l.foldl (fun top a => if a.criteria = c then max top a.tier else top) t ∧
    ∀ a ∈ l, a.criteria = c →
      a.tier ≤ l.foldl (fun top a => if a.criteria = c then max top a.tier else top) t := by
  induction l with
  | nil => simp
  | cons x xs ih =>
    intro t
    simp only [List.foldl_cons]
    have := ih (if x.criteria = c then max t x.tier else t)
    refine ⟨Nat.le_trans (by split <;> omega) this.1, fun a ha hc => ?_⟩
    rcases List.mem_cons.1 ha with e | ha
    · subst e
      refine Nat.le_trans ?_ this.1
      rw [ite_eq_left hc]; exact Nat.le_max_right _ _
    · exact this.2 a ha hc

/-- **AWARD-1.** `topTiers` is at least every tier earned in its criteria. -/
theorem topTier_max (l : List Award) (a) (h : a ∈ l) : a.tier ≤ topTier l a.criteria :=
  (topTier_ge a.criteria l 0).2 a h rfl

def isTop (awards : List Award) (a : Award) : Bool := a.tier = topTier awards a.criteria

/-- One award's turn: the top tier is awarded unless held, any other revoked. -/
def turn (awards : List Award) (held : List Award) (a : Award) : List Award :=
  if isTop awards a then (if a ∈ held then held else a :: held)
  else held.filter (· ≠ a)

def pass (awards held : List Award) : List Award := awards.foldl (turn awards) held

theorem mem_turn (awards held a x) :
    x ∈ turn awards held a ↔ (x = a ∧ isTop awards a) ∨ (x ≠ a ∧ x ∈ held) ∨ (x = a ∧ x ∈ held ∧ isTop awards a) := by
  unfold turn
  by_cases t : isTop awards a
  · rw [ite_eq_left t]
    by_cases e : x = a
    · subst e; split <;> simp_all
    · split <;> simp [e]
  · rw [ite_eq_right t]
    simp only [List.mem_filter, decide_eq_true_eq]
    constructor
    · rintro ⟨h, ne⟩; exact Or.inr (Or.inl ⟨ne, h⟩)
    · rintro (⟨_, h⟩ | ⟨ne, h⟩ | ⟨_, _, h⟩)
      · exact absurd h t
      · exact ⟨h, ne⟩
      · exact absurd h t

theorem mem_foldl (awards : List Award) (todo : List Award) : ∀ held x,
    x ∈ todo.foldl (turn awards) held ↔
      (x ∈ todo ∧ isTop awards x) ∨ (x ∉ todo ∧ x ∈ held) := by
  induction todo with
  | nil => simp
  | cons a as ih =>
    intro held x
    rw [List.foldl_cons, ih, mem_turn]
    by_cases e : x = a
    · subst e
      by_cases t : isTop awards x <;> by_cases m : x ∈ as <;> simp [t, m]
    · simp [e]

/--
**AWARD-2.** After a successful pass GitLab holds, of the awards recorded here,
exactly the top tier of each criteria.
-/
theorem pass_holds_top (awards held) (only : ∀ x ∈ held, x ∈ awards) (x : Award) :
    x ∈ pass awards held ↔ x ∈ awards ∧ isTop awards x := by
  rw [pass, mem_foldl]
  constructor
  · rintro (h | ⟨n, h⟩)
    · exact h
    · exact absurd (only x h) n
  · exact Or.inl

/-- **AWARD-3.** A pass never makes GitLab hold one award twice. -/
theorem pass_nodup (awards held) (h : held.Nodup) : (pass awards held).Nodup := by
  unfold pass
  generalize awards = all at *
  suffices ∀ (todo held : List Award), held.Nodup → (todo.foldl (turn all) held).Nodup from
    this all held h
  intro todo
  induction todo with
  | nil => exact fun _ h => h
  | cons a as ih =>
    intro held h
    refine ih _ ?_
    unfold turn; split
    · split
      · exact h
      · exact List.nodup_cons.2 ⟨by assumption, h⟩
    · exact List.filter_sublist.nodup h

/-- A delivery row: status and the GitLab award ID. -/
def transition {α : Type} [DecidableEq α] (row read next : α) : α × Bool :=
  if row = read then (next, true) else (row, false)

/-- **AWARD-4.** `transitionAward` never overwrites a row that changed since it was read. -/
theorem cas_keeps_concurrent_write {α} [DecidableEq α] (row read next : α) (h : row ≠ read) :
    transition row read next = (row, false) := by
  simp [transition, h]

end Proofs.Bootstrap.Awards
