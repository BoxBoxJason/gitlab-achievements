/-!
# Ranks and tiers

Models `allTimeLeaderboard`, `rankOf` and `tierReached` (`internal/api`).
-/
namespace Proofs.Api.Ranking

/-- `ORDER BY exp_total DESC, git_lab_user_id ASC`. -/
def ahead (a b : Nat × Nat) : Prop := b.1 < a.1 ∨ (a.1 = b.1 ∧ a.2 < b.2)

instance : DecidableRel ahead := fun a b => by unfold ahead; infer_instance

theorem irrefl (a) : ¬ ahead a a := by unfold ahead; omega
theorem asymm {a b} (h : ahead a b) : ¬ ahead b a := by unfold ahead at *; omega

/-- **RANK-1.** With unique user IDs the order is total, so pages neither overlap nor skip. -/
theorem total (a b : Nat × Nat) (h : a.2 ≠ b.2) : ahead a b ∨ ahead b a := by unfold ahead; omega

/--
**RANK-2.** A user's position in the sorted board, which is their listed rank,
is one more than the number of users ahead of them, which is `rankOf`.
-/
theorem position_is_rank (board : List (Nat × Nat)) (sorted : board.Pairwise ahead)
    (i : Nat) (hi : i < board.length) :
    board.countP (fun x => ahead x board[i]) + 1 = i + 1 := by
  induction board generalizing i with
  | nil => simp at hi
  | cons x xs ih =>
    obtain ⟨hx, hs⟩ := List.pairwise_cons.1 sorted
    cases i with
    | zero =>
      have : xs.countP (fun y => ahead y x) = 0 :=
        List.countP_eq_zero.2 fun y hy => by simpa using asymm (hx y hy)
      simp [irrefl, this]
    | succ i =>
      have hi' : i < xs.length := by simpa using hi
      have := hx xs[i] (List.getElem_mem hi')
      simp only [List.getElem_cons_succ, List.countP_cons, decide_eq_true_eq, ite_eq_left this]
      have := ih hs i hi'
      omega

structure Def where
  tier : Nat
  threshold : Nat

def tierReached (count : Nat) (defs : List Def) : Nat :=
  (defs.takeWhile fun d => d.threshold ≤ count).foldl (fun t d => max t d.tier) 0

theorem foldl_max (l : List Def) : ∀ a,
    a ≤ l.foldl (fun t d => max t d.tier) a ∧ ∀ d ∈ l, d.tier ≤ l.foldl (fun t d => max t d.tier) a := by
  induction l with
  | nil => simp
  | cons x xs ih =>
    intro a
    have := ih (max a x.tier)
    refine ⟨Nat.le_trans (Nat.le_max_left _ _) this.1, fun d hd => ?_⟩
    rcases List.mem_cons.1 hd with e | hd
    · subst e; exact Nat.le_trans (Nat.le_max_right _ _) this.1
    · exact this.2 d hd

/--
**RANK-3.** Over definitions sorted by threshold, `tierReached` covers every
reached tier, despite stopping at the first unreached one.
-/
theorem tierReached_covers (count : Nat) (defs : List Def)
    (sorted : defs.Pairwise fun a b => a.threshold ≤ b.threshold)
    (d : Def) (hd : d ∈ defs) (reached : d.threshold ≤ count) :
    d.tier ≤ tierReached count defs := by
  refine (foldl_max _ 0).2 d ?_
  induction defs with
  | nil => simp at hd
  | cons x xs ih =>
    obtain ⟨hx, hs⟩ := List.pairwise_cons.1 sorted
    have xle : x.threshold ≤ count := by
      rcases List.mem_cons.1 hd with e | h
      · subst e; exact reached
      · exact Nat.le_trans (hx d h) reached
    rw [List.takeWhile_cons_of_pos (by simpa using xle)]
    rcases List.mem_cons.1 hd with e | h
    · exact e ▸ List.mem_cons_self
    · exact List.mem_cons_of_mem _ (ih hs h)

end Proofs.Api.Ranking
