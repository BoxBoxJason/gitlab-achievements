/-!
# Backfill resume watermark

Models `list`, `finish` and `flushLocked` (`internal/backfill/schedule.go`).
`P` says which project IDs exist and are group-owned. Projects are listed in ID
order.
-/
namespace Proofs.Sync.Backfill

structure State where
  inflight : List Nat
  done : Nat → Prop
  listed : Nat
  last : Nat

def empty : State := ⟨[], fun _ => False, 0, 0⟩

structure Inv (P : Nat → Prop) (s : State) : Prop where
  accounted : ∀ q, P q → q ≤ s.listed → s.done q ∨ q ∈ s.inflight
  below : ∀ q ∈ s.inflight, s.last < q
  bounded : s.last ≤ s.listed
  passed : ∀ q, P q → q ≤ s.last → s.done q

/-- The next project of the ascending listing: no existing project lies between. -/
def list (s : State) (id : Nat) : State :=
  { s with inflight := id :: s.inflight, listed := id }

def finish (s : State) (id : Nat) : State :=
  { s with inflight := s.inflight.filter (· ≠ id), done := fun q => q = id ∨ s.done q }

def watermark (listed : Nat) (inflight : List Nat) : Nat :=
  inflight.foldl (fun w q => min w (q - 1)) listed

/-- `flushLocked`, `gone` being the IDs the listing passed without finding. -/
def flush (s : State) (gone : Nat → Bool) : State :=
  let kept := s.inflight.filter fun q => !gone q
  { s with inflight := kept, last := max s.last (watermark s.listed kept) }

theorem watermark_spec (l : List Nat) : ∀ w,
    watermark w l ≤ w ∧ ∀ q ∈ l, watermark w l ≤ q - 1 := by
  induction l with
  | nil => simp [watermark]
  | cons x xs ih =>
    intro w
    have := ih (min w (x - 1))
    simp only [watermark, List.foldl_cons] at this ⊢
    refine ⟨Nat.le_trans this.1 (Nat.min_le_left _ _), fun q hq => ?_⟩
    rcases List.mem_cons.1 hq with e | hq
    · subst e; exact Nat.le_trans this.1 (Nat.min_le_right _ _)
    · exact this.2 q hq

theorem inv_empty (P) (h0 : ¬ P 0) : Inv P empty where
  accounted q hq h := by
    have : q = 0 := Nat.le_zero.1 h
    exact absurd (this ▸ hq) h0
  below _ h := by simp [empty] at h
  bounded := Nat.le_refl _
  passed q hq h := by
    have : q = 0 := Nat.le_zero.1 h
    exact absurd (this ▸ hq) h0

theorem inv_list {P s id} (i : Inv P s) (hlt : s.listed < id)
    (next : ∀ q, P q → s.listed < q → id ≤ q) : Inv P (list s id) where
  accounted q hq h := by
    simp only [list] at h ⊢
    by_cases hl : q ≤ s.listed
    · exact (i.accounted q hq hl).imp (fun d => d) (List.mem_cons_of_mem _)
    · have := next q hq (by omega)
      exact Or.inr (List.mem_cons.2 (Or.inl (by omega)))
  below q hq := by
    rcases List.mem_cons.1 hq with e | hq
    · have := i.bounded; simp only [list]; omega
    · exact i.below q hq
  bounded := by have := i.bounded; simp only [list]; omega
  passed := i.passed

theorem inv_finish {P s id} (i : Inv P s) : Inv P (finish s id) where
  accounted q hq h := by
    by_cases e : q = id
    · exact Or.inl (Or.inl e)
    rcases i.accounted q hq h with h | h
    · exact Or.inl (Or.inr h)
    · exact Or.inr (List.mem_filter.2 ⟨h, by simpa using e⟩)
  below q hq := i.below q (List.mem_filter.1 hq).1
  bounded := i.bounded
  passed q hq h := Or.inr (i.passed q hq h)

/--
**BACK-1.** Flushing keeps the invariant: the saved `LastProjectID` never passes
a project still to be walked, so a resume (`IDAfter = LastProjectID`) skips only
finished ones.
-/
theorem inv_flush {P s gone} (i : Inv P s) (hg : ∀ q, gone q = true → ¬ P q) :
    Inv P (flush s gone) := by
  have acc : ∀ q, P q → q ≤ s.listed → s.done q ∨ q ∈ s.inflight.filter fun q => !gone q := by
    intro q hq h
    refine (i.accounted q hq h).imp id fun m => List.mem_filter.2 ⟨m, ?_⟩
    cases e : gone q
    · rfl
    · exact absurd hq (hg q e)
  have spec := watermark_spec (s.inflight.filter fun q => !gone q) s.listed
  constructor
  · exact acc
  · intro q hq
    have a := i.below q (List.mem_filter.1 hq).1
    have b := spec.2 q hq
    simp only [flush]; omega
  · have := i.bounded; have := spec.1; simp only [flush]; omega
  · intro q hq h
    simp only [flush] at h
    by_cases hl : q ≤ s.last
    · exact i.passed q hq hl
    have w : q ≤ watermark s.listed (s.inflight.filter fun q => !gone q) := by omega
    rcases acc q hq (Nat.le_trans w spec.1) with d | m
    · exact d
    · have := spec.2 q m
      have := i.below q (List.mem_filter.1 m).1
      omega

/-- **BACK-2.** The resume watermark never moves backwards. -/
theorem last_mono (s gone) : s.last ≤ (flush s gone).last := Nat.le_max_left _ _

/-! ## `BACKFILL_SINCE` -/

/-- The events walk asks for dates from `date(since)` on. -/
def listed (since event : Nat) : Bool := since / 86400 ≤ event / 86400

/-- It then drops the events before `since` itself. -/
def counted (since event : Nat) : Bool := listed since event && since ≤ event

/-- **BACK-3.** Every event from `since` on is counted. -/
theorem since_covered (since event : Nat) (h : since ≤ event) : counted since event = true := by
  simp [counted, listed, h]; omega

/-- **BACK-4.** Nothing before `BACKFILL_SINCE` is counted. -/
theorem nothing_before_since (since event : Nat) (h : counted since event = true) : since ≤ event := by
  simp [counted] at h; exact h.2

end Proofs.Sync.Backfill
