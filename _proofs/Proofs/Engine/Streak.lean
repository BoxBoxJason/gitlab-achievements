/-!
# Activity streaks

Models `internal/engine/day_totals.go` and `computeDayTotals` in
`internal/engine/days.go`. A day is an `Int` (days since an epoch) and a
day set is a predicate on days.
-/
namespace Proofs.Engine.Streak

/-- The `n` days starting at `a` are all in `S`. -/
def IsRun (S : Int → Prop) (a : Int) (n : Nat) : Prop :=
  ∀ i : Nat, i < n → S (a + i)

/-- `L` is the length of the longest run of consecutive days in `S`. -/
structure Longest (S : Int → Prop) (L : Nat) : Prop where
  attained : ∃ a, IsRun S a L
  bound : ∀ a n, IsRun S a n → n ≤ L

/-- `S` with the day `d` added. -/
def insert (S : Int → Prop) (d : Int) : Int → Prop := fun x => x = d ∨ S x

/-- `k` is the number of days of `S` directly before `d`. -/
structure Before (S : Int → Prop) (d : Int) (k : Nat) : Prop where
  run : IsRun S (d - k) k
  stop : ¬ S (d - k - 1)

/-- `k` is the number of days of `S` directly after `d`. -/
structure After (S : Int → Prop) (d : Int) (k : Nat) : Prop where
  run : IsRun S (d + 1) k
  stop : ¬ S (d + 1 + k)

/-- The run `updatedDayTotals` measures through a new day is a run of the new set. -/
theorem through_isRun {S d b f} (hb : Before (insert S d) d b) (hf : After (insert S d) d f) :
    IsRun (insert S d) (d - b) (b + 1 + f) := by
  intro i hi
  by_cases h1 : i < b
  · exact hb.run i h1
  by_cases h2 : i = b
  · left; omega
  have := hf.run (i - b - 1) (by omega)
  have e : d + 1 + ((i - b - 1 : Nat) : Int) = d - b + i := by omega
  rwa [e] at this

/-- Every run of the new set that contains the new day fits in the measured run. -/
theorem through_maximal {S d b f} (hb : Before (insert S d) d b) (hf : After (insert S d) d f)
    {a n} (h : IsRun (insert S d) a n) (hlo : a ≤ d) (hhi : d < a + n) : n ≤ b + 1 + f := by
  have low : d - b ≤ a := by
    refine Classical.byContradiction fun hc => hb.stop ?_
    have := h (d - b - 1 - a).toNat (by omega)
    have e : a + ((d - b - 1 - a).toNat : Int) = d - b - 1 := by omega
    rwa [e] at this
  have high : a + n ≤ d + 1 + f := by
    refine Classical.byContradiction fun hc => hf.stop ?_
    have := h (d + 1 + f - a).toNat (by omega)
    have e : a + ((d + 1 + f - a).toNat : Int) = d + 1 + f := by omega
    rwa [e] at this
  omega

/--
**ENG-STREAK-1.** The incremental streak equals a recomputation: the longest
run after adding `d` is the old longest run or the run through `d`.
-/
theorem longest_insert {S d b f L} (hL : Longest S L)
    (hb : Before (insert S d) d b) (hf : After (insert S d) d f) :
    Longest (insert S d) (max L (b + 1 + f)) := by
  constructor
  · by_cases h : L ≤ b + 1 + f
    · rw [Nat.max_eq_right h]; exact ⟨d - b, through_isRun hb hf⟩
    · rw [Nat.max_eq_left (by omega)]
      obtain ⟨a, ha⟩ := hL.attained
      exact ⟨a, fun i hi => Or.inr (ha i hi)⟩
  · intro a n h
    by_cases hin : a ≤ d ∧ d < a + n
    · exact Nat.le_trans (through_maximal hb hf h hin.1 hin.2) (Nat.le_max_right _ _)
    · refine Nat.le_trans (hL.bound a n fun i hi => ?_) (Nat.le_max_left _ _)
      rcases h i hi with e | hs
      · exact absurd ⟨(by omega : a ≤ d), (by omega : d < a + n)⟩ hin
      · exact hs

/-! ## Recomputation from the sorted day set -/

/-- The loop state of `computeDayTotals`. -/
structure Fold where
  streak : Nat
  run : Nat
  previous : Option Int

/-- One iteration of the loop in `computeDayTotals`. -/
def step (s : Fold) (date : Int) : Fold :=
  let run := if s.previous = some (date - 1) then s.run + 1 else 1
  { streak := max s.streak run, run, previous := some date }

/-- What the loop state means once the days of `S` have been visited. -/
structure Inv (S : Int → Prop) (s : Fold) : Prop where
  longest : Longest S s.streak
  none : s.previous = Option.none → (∀ x, ¬ S x) ∧ s.run = 0
  some : ∀ p, s.previous = Option.some p →
    S p ∧ (∀ x, S x → x ≤ p) ∧ Before S (p + 1) s.run

theorem inv_start : Inv (fun _ => False) ⟨0, 0, none⟩ where
  longest := ⟨⟨0, fun _ h => absurd h (Nat.not_lt_zero _)⟩, fun a n h => by
    cases n with
    | zero => exact Nat.le_refl _
    | succ n => exact (h 0 (by omega)).elim⟩
  none := fun _ => ⟨fun _ h => h, rfl⟩
  some := fun _ h => by simp at h

theorem inv_step {S s d} (h : Inv S s) (hgt : ∀ x, S x → x < d) :
    Inv (insert S d) (step s d) := by
  have aft : After (insert S d) d 0 := by
    refine ⟨fun _ h => absurd h (by omega), ?_⟩
    rintro (e | hs)
    · omega
    · have := hgt _ hs; omega
  have bef : Before (insert S d) d (if s.previous = some (d - 1) then s.run else 0) := by
    split
    · rename_i hp
      obtain ⟨_, _, hb⟩ := h.some _ hp
      have e : d - 1 + 1 = d := by omega
      rw [e] at hb
      refine ⟨fun i hi => Or.inr (hb.run i hi), ?_⟩
      rintro (e | hs)
      · omega
      · exact hb.stop hs
    · rename_i hp
      refine ⟨fun _ h => absurd h (by omega), ?_⟩
      rintro (e | hs)
      · omega
      cases hq : s.previous with
      | none => exact (h.none hq).1 _ hs
      | some p =>
        obtain ⟨hSp, hmax, _⟩ := h.some p hq
        have h1 := hmax _ hs
        have h2 := hgt p hSp
        have : p = d - 1 := by omega
        exact hp (by rw [hq, this])
  have hrun : (if s.previous = some (d - 1) then s.run + 1 else 1)
      = (if s.previous = some (d - 1) then s.run else 0) + 1 := by split <;> rfl
  constructor
  · have := longest_insert h.longest bef aft
    simpa [step, hrun, Nat.add_assoc] using this
  · intro hn; simp [step] at hn
  · intro p hp
    have : p = d := by simp [step] at hp; omega
    subst this
    refine ⟨Or.inl rfl, ?_, ?_⟩
    · rintro x (e | hs)
      · omega
      · have := hgt x hs; omega
    · have thr := through_isRun bef aft
      simp only [step, hrun]
      generalize (if s.previous = some (p - 1) then s.run else 0) = k at bef thr ⊢
      have e : p + 1 - ((k + 1 : Nat) : Int) = p - k := by omega
      refine ⟨?_, ?_⟩
      · rw [e]; simpa using thr
      · rw [e]; exact bef.stop

theorem inv_foldl (l : List Int) :
    ∀ (S : Int → Prop) (s : Fold), Inv S s → l.Pairwise (· < ·) → (∀ x, S x → ∀ y ∈ l, x < y) →
      Inv (fun x => S x ∨ x ∈ l) (l.foldl step s) := by
  induction l with
  | nil => intro S s h _ _; simpa using h
  | cons d l ih =>
    intro S s h hp hlt
    obtain ⟨hd, hp⟩ := List.pairwise_cons.1 hp
    have h' := inv_step h (fun x hx => hlt x hx d (by simp))
    have := ih _ _ h' hp (by
      rintro x (e | hs) y hy
      · subst e; exact hd y hy
      · exact hlt x hs y (by simp [hy]))
    have e : (fun x => insert S d x ∨ x ∈ l) = (fun x => S x ∨ x ∈ d :: l) := by
      funext x
      simp only [insert, List.mem_cons, eq_iff_iff]
      constructor
      · rintro ((h | h) | h)
        · exact Or.inr (Or.inl h)
        · exact Or.inl h
        · exact Or.inr (Or.inr h)
      · rintro (h | h | h)
        · exact Or.inl (Or.inr h)
        · exact Or.inl (Or.inl h)
        · exact Or.inr h
    rw [e] at this
    exact this

/--
**ENG-STREAK-2.** `computeDayTotals`, run over the days in ascending order,
returns the longest run of the day set.
-/
theorem compute_longest (l : List Int) (h : l.Pairwise (· < ·)) :
    Longest (fun x => x ∈ l) (l.foldl step ⟨0, 0, none⟩).streak := by
  have := (inv_foldl l _ _ inv_start h (fun _ h => h.elim)).longest
  simpa using this

/-! ## Measuring a long run by bisection (`longRun`) -/

/-- The bisection loop of `longRun`, `complete` being `spanComplete`. -/
def bisect (complete : Nat → Bool) (full part : Nat) : Nat :=
  if h : part - full > 1 then
    let middle := full + (part - full) / 2
    if complete middle then bisect complete middle part else bisect complete full middle
  else full
termination_by part - full

/--
**ENG-STREAK-3.** When `complete n` means `n ≤ r`, bisection between a
complete and an incomplete length returns `r`.
-/
theorem bisect_correct (complete : Nat → Bool) (r : Nat)
    (hc : ∀ n, complete n = true ↔ n ≤ r) (full part : Nat)
    (hf : full ≤ r) (hp : r < part) : bisect complete full part = r := by
  induction full, part using bisect.induct (complete := complete) with
  | case1 full part h middle hm ih =>
    rw [bisect]; simp only [dite_eq_left h]
    change (if complete middle then bisect complete middle part else bisect complete full middle) = r
    rw [ite_eq_left hm]
    exact ih ((hc _).1 hm) hp
  | case2 full part h middle hm ih =>
    rw [bisect]; simp only [dite_eq_left h]
    change (if complete middle then bisect complete middle part else bisect complete full middle) = r
    rw [ite_eq_right hm]
    exact ih hf (Nat.lt_of_not_le fun hle => hm ((hc _).2 hle))
  | case3 full part h => rw [bisect]; simp only [dite_eq_right h]; omega

/--
`consecutiveDays`: `run` counts the active days within the first `window`
days, and longer runs are measured by `longRun`.
-/
def consecutive (complete : Nat → Bool) (window run longest : Nat) : Nat :=
  if run < window ∨ longest ≤ window then run
  else if complete longest then longest else bisect complete window longest

/--
**ENG-STREAK-4.** `consecutiveDays` returns the true run length `r`, given that
the stored streak `longest` bounds it.
-/
theorem consecutive_correct (complete : Nat → Bool) (r window longest : Nat)
    (hc : ∀ n, complete n = true ↔ n ≤ r) (hr : r ≤ longest) :
    consecutive complete window (min r window) longest = r := by
  unfold consecutive
  split
  · omega
  split
  · rename_i h; have := (hc _).1 h; omega
  · rename_i h
    refine bisect_correct complete r hc window longest (by omega) ?_
    exact Nat.lt_of_le_of_ne hr fun e => h ((hc _).2 (by omega))

/--
**ENG-STREAK-5.** `spanComplete`: with one row per date, the rows in a span
number as many as its days exactly when every day is active.
-/
theorem span_count (dates : List Int) (hn : dates.Nodup) (lo : Int) (n : Nat) :
    (dates.filter fun d => decide (lo ≤ d ∧ d < lo + n)).length = n ↔
      ∀ i : Nat, i < n → lo + i ∈ dates := by
  have key : ∀ n : Nat,
      (dates.filter fun d => decide (lo ≤ d ∧ d < lo + n)).length ≤ n ∧
      ((dates.filter fun d => decide (lo ≤ d ∧ d < lo + n)).length = n ↔
        ∀ i : Nat, i < n → lo + i ∈ dates) := by
    intro n
    induction n with
    | zero =>
      have e : (dates.filter fun d => decide (lo ≤ d ∧ d < lo + ((0 : Nat) : Int))) = [] := by
        refine List.filter_eq_nil_iff.2 fun d _ => ?_
        simp only [decide_eq_true_eq]; omega
      rw [e]; simp
    | succ n ih =>
      have split : (dates.filter fun d => decide (lo ≤ d ∧ d < lo + ((n + 1 : Nat) : Int))).length
          = (dates.filter fun d => decide (lo ≤ d ∧ d < lo + n)).length + dates.count (lo + n) := by
        clear ih hn
        induction dates with
        | nil => rfl
        | cons x xs ihx =>
          simp only [List.filter_cons, List.count_cons, decide_eq_true_eq, beq_iff_eq]
          by_cases h1 : lo ≤ x ∧ x < lo + n
          · have h2 : lo ≤ x ∧ x < lo + ((n + 1 : Nat) : Int) := by omega
            have h3 : x ≠ lo + n := by omega
            rw [ite_eq_left h2, ite_eq_left h1, ite_eq_right h3]
            simp only [List.length_cons]; omega
          by_cases h3 : x = lo + n
          · have h2 : lo ≤ x ∧ x < lo + ((n + 1 : Nat) : Int) := by omega
            rw [ite_eq_left h2, ite_eq_right h1, ite_eq_left h3]
            simp only [List.length_cons]; omega
          · have h2 : ¬ (lo ≤ x ∧ x < lo + ((n + 1 : Nat) : Int)) := by omega
            rw [ite_eq_right h2, ite_eq_right h1, ite_eq_right h3]; omega
      have c1 : dates.count (lo + n) ≤ 1 := List.nodup_iff_count.1 hn _
      have c2 : lo + n ∈ dates ↔ dates.count (lo + n) = 1 := by
        rw [← List.count_pos_iff]; omega
      refine ⟨by omega, ?_⟩
      constructor
      · intro h i hi
        by_cases e : i = n
        · subst e; exact c2.2 (by omega)
        · exact ih.2.1 (by omega) i (by omega)
      · intro h
        have h1 := ih.2.2 fun i hi => h i (by omega)
        have h2 := c2.1 (h n (by omega))
        omega
  exact (key n).2

end Proofs.Engine.Streak
