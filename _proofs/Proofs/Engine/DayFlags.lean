/-!
# Active, night-owl and early-bird day counters

Models `recordActivityDay`, `latchClockWindow` and `dayTotals.after`
(`internal/engine/days.go`, `day_totals.go`).
-/
namespace Proofs.Engine.DayFlags

structure Day where
  date : Int
  nightOwl : Bool
  earlyBird : Bool
  deriving DecidableEq

/-- `recordActivityDay` on the user's day rows. -/
def record : List Day → Day → List Day
  | [], n => [n]
  | d :: ds, n =>
    if d.date = n.date then
      ⟨d.date, d.nightOwl || n.nightOwl, d.earlyBird || n.earlyBird⟩ :: ds
    else d :: record ds n

structure Totals where
  active : Nat
  nightOwl : Nat
  earlyBird : Nat
  deriving DecidableEq

/-- A recomputation over every row. -/
def recompute (ds : List Day) : Totals :=
  ⟨ds.length, ds.countP (·.nightOwl), ds.countP (·.earlyBird)⟩

structure Change where
  added : Bool
  nightOwl : Bool
  earlyBird : Bool

/-- What `recordActivityDay` reports it changed. -/
def change : List Day → Day → Change
  | [], n => ⟨true, n.nightOwl, n.earlyBird⟩
  | d :: ds, n =>
    if d.date = n.date then ⟨false, n.nightOwl && !d.nightOwl, n.earlyBird && !d.earlyBird⟩
    else change ds n

/-- `dayTotals.after`. -/
def after (t : Totals) (c : Change) : Totals :=
  ⟨t.active + c.added.toNat, t.nightOwl + c.nightOwl.toNat, t.earlyBird + c.earlyBird.toNat⟩

/-- **ENG-DAYS-1.** The incremental day counters equal a recomputation from the rows. -/
theorem after_eq_recompute (ds : List Day) (n : Day) :
    after (recompute ds) (change ds n) = recompute (record ds n) := by
  induction ds with
  | nil =>
    cases h : n.nightOwl <;> cases h' : n.earlyBird <;> simp [after, recompute, change, record, h, h']
  | cons d ds ih =>
    by_cases hd : d.date = n.date
    · simp only [change, record, hd, ite_true, after, recompute, List.length_cons, List.countP_cons]
      cases d.nightOwl <;> cases n.nightOwl <;> cases d.earlyBird <;> cases n.earlyBird <;> simp
    · simp only [change, record, hd, ite_false]
      simp only [after, recompute, Totals.mk.injEq, List.length_cons, List.countP_cons] at ih ⊢
      omega

/-- **ENG-DAYS-2.** Day flags latch: recording never clears one or removes a day. -/
theorem counters_mono (ds : List Day) (n : Day) :
    (recompute ds).active ≤ (recompute (record ds n)).active ∧
    (recompute ds).nightOwl ≤ (recompute (record ds n)).nightOwl ∧
    (recompute ds).earlyBird ≤ (recompute (record ds n)).earlyBird := by
  rw [← after_eq_recompute]
  simp only [after]; omega

theorem mem_dates_record (ds n x) (h : x ∈ (record ds n).map Day.date) :
    x = n.date ∨ x ∈ ds.map Day.date := by
  induction ds with
  | nil => simp [record] at h; exact Or.inl h
  | cons d ds ih =>
    simp only [record] at h
    split at h
    · exact Or.inr (by simpa using h)
    · simp only [List.map_cons, List.mem_cons] at h ⊢
      rcases h with h | h
      · exact Or.inr (Or.inl h)
      · rcases ih h with h | h
        · exact Or.inl h
        · exact Or.inr (Or.inr h)

/-- **ENG-DAYS-3.** There is one row per date. -/
theorem record_nodup (ds n) (h : (ds.map Day.date).Nodup) : ((record ds n).map Day.date).Nodup := by
  induction ds with
  | nil => simp [record]
  | cons d ds ih =>
    simp only [List.map_cons, List.nodup_cons] at h
    simp only [record]
    split
    · simpa using h
    · rename_i hd
      simp only [List.map_cons, List.nodup_cons]
      refine ⟨fun hm => ?_, ih h.2⟩
      rcases mem_dates_record _ _ _ hm with e | e
      · exact hd e
      · exact h.1 e

/-- The clock windows of `clockWindowOf`, from the hour of day. -/
def nightOwl (hour : Nat) : Bool := hour < 5
def earlyBird (hour : Nat) : Bool := 5 ≤ hour && hour < 8

/-- **ENG-DAYS-4.** No activity is both night-owl and early-bird. -/
theorem windows_disjoint (h : Nat) : ¬ (nightOwl h = true ∧ earlyBird h = true) := by
  simp [nightOwl, earlyBird]; omega

end Proofs.Engine.DayFlags
