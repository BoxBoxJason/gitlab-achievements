/-!
# Deduplication, cumulative counters and tier awards

Models `processIn`, `evaluate`, `incrementCounter` and `awardReachedTiers`
(`internal/engine/engine.go`, `evaluate.go`, `records.go`). Each event is one
serialized transaction.
-/
namespace Proofs.Engine.Counting

structure Event where
  key : String
  criteria : String
  weight : Nat

structure Tier where
  id : Nat
  criteria : String
  threshold : Nat
  deriving DecidableEq

structure State where
  processed : List String
  counter : String → Nat
  held : List Nat

def empty : State := ⟨[], fun _ => 0, []⟩

/-- The tiers `awardReachedTiers` records: reached and not held. -/
def reached (defs : List Tier) (held : List Nat) (c : String) (n : Nat) : List Nat :=
  (defs.filter fun t => t.criteria = c ∧ t.threshold ≤ n ∧ t.id ∉ held).map Tier.id

def process (defs : List Tier) (s : State) (e : Event) : State :=
  if e.key ∈ s.processed then s else
  let n := s.counter e.criteria + e.weight
  { processed := e.key :: s.processed
    counter := fun c => if c = e.criteria then n else s.counter c
    held := s.held ++ reached defs s.held e.criteria n }

def run (defs : List Tier) (es : List Event) : State := es.foldl (process defs) empty

/-- **ENG-DEDUP-1.** Processing an event a second time changes nothing. -/
theorem process_idempotent (defs s e) :
    process defs (process defs s e) e = process defs s e := by
  by_cases h : e.key ∈ s.processed
  · simp [process, h]
  · simp [process, h]

/-- **ENG-DEDUP-2.** A processed key stays processed, so later redeliveries are no-ops. -/
theorem processed_mono (defs s e k) (h : k ∈ s.processed) : k ∈ (process defs s e).processed := by
  unfold process; split
  · exact h
  · exact List.mem_cons_of_mem _ h

/-- **ENG-COUNT-1.** A cumulative counter never decreases. -/
theorem counter_mono (defs s e c) : s.counter c ≤ (process defs s e).counter c := by
  unfold process; split
  · exact Nat.le_refl _
  · dsimp only; split
    · rename_i h; subst h; omega
    · exact Nat.le_refl _

/-- The events of `es` that are first of their key. -/
def fresh (seen : List String) : List Event → List Event
  | [] => []
  | e :: es => if e.key ∈ seen then fresh seen es else e :: fresh (e.key :: seen) es

def total (c : String) (es : List Event) : Nat :=
  ((es.filter fun e => e.criteria = c).map Event.weight).sum

theorem counter_foldl (defs es) : ∀ s c,
    (es.foldl (process defs) s).counter c = s.counter c + total c (fresh s.processed es) := by
  induction es with
  | nil => intro s c; simp [fresh, total]
  | cons e es ih =>
    intro s c
    rw [List.foldl_cons, ih]
    by_cases h : e.key ∈ s.processed
    · simp [process, h, fresh]
    · simp only [process, h, ite_false, fresh, total, List.filter_cons, decide_eq_true_eq]
      by_cases hc : c = e.criteria
      · subst hc; simp; omega
      · have : ¬ e.criteria = c := fun x => hc x.symm
        simp [hc, this]

/--
**ENG-COUNT-2.** A counter is the total weight of the distinct events of its
criteria, however often and in whatever order they are redelivered.
-/
theorem counter_exact (defs es c) : (run defs es).counter c = total c (fresh [] es) := by
  unfold run; rw [counter_foldl]; simp [empty]

theorem mem_reached {defs held c n i} :
    i ∈ reached defs held c n ↔
      ∃ t ∈ defs, t.id = i ∧ t.criteria = c ∧ t.threshold ≤ n ∧ t.id ∉ held := by
  simp only [reached, List.mem_map, List.mem_filter, decide_eq_true_eq]
  constructor
  · rintro ⟨t, ⟨ht, h⟩, e⟩; exact ⟨t, ht, e, h⟩
  · rintro ⟨t, ht, e, h⟩; exact ⟨t, ⟨ht, h⟩, e⟩

/-- Every held tier was reached, and every reached tier is held. -/
structure Consistent (defs : List Tier) (s : State) : Prop where
  sound : ∀ i ∈ s.held, ∃ t ∈ defs, t.id = i ∧ t.threshold ≤ s.counter t.criteria
  complete : ∀ t ∈ defs, t.threshold ≤ s.counter t.criteria → t.id ∈ s.held

theorem process_consistent {defs s e} (h : Consistent defs s) :
    Consistent defs (process defs s e) := by
  by_cases hk : e.key ∈ s.processed
  · simpa [process, hk] using h
  constructor
  · intro i hi
    have mono := counter_mono defs s e
    simp only [process, hk, ite_false, List.mem_append] at hi mono ⊢
    rcases hi with hi | hi
    · obtain ⟨t, ht, e1, e2⟩ := h.sound i hi
      exact ⟨t, ht, e1, Nat.le_trans e2 (mono _)⟩
    · obtain ⟨t, ht, e1, e2, e3, _⟩ := mem_reached.1 hi
      exact ⟨t, ht, e1, by simp [e2]; exact e3⟩
  · intro t ht hle
    simp only [process, hk, ite_false, List.mem_append] at hle ⊢
    by_cases hheld : t.id ∈ s.held
    · exact Or.inl hheld
    by_cases hc : t.criteria = e.criteria
    · rw [ite_eq_left hc] at hle
      exact Or.inr (mem_reached.2 ⟨t, ht, rfl, hc, hle, hheld⟩)
    · rw [ite_eq_right hc] at hle
      exact Or.inl (h.complete t ht hle)

/--
**ENG-AWARD-1.** With unchanging definitions whose thresholds are positive, the
held tiers are exactly the reached ones.
-/
theorem awards_exact (defs : List Tier) (hpos : ∀ t ∈ defs, 0 < t.threshold) (es) :
    Consistent defs (run defs es) := by
  have start : Consistent defs empty :=
    ⟨fun _ h => by simp [empty] at h, fun t ht h => by
      have := hpos t ht; simp [empty] at h; omega⟩
  unfold run
  generalize empty = s at start ⊢
  induction es generalizing s with
  | nil => exact start
  | cons e es ih => exact ih _ (process_consistent start)

/-- **ENG-AWARD-2.** A tier is awarded at most once. -/
theorem held_nodup (defs : List Tier) (hn : (defs.map Tier.id).Nodup) (s e)
    (h : s.held.Nodup) : (process defs s e).held.Nodup := by
  unfold process; split
  · exact h
  refine List.nodup_append.2 ⟨h, ?_, ?_⟩
  · exact (List.filter_sublist.map _).nodup hn
  · intro a ha b hb eq
    obtain ⟨t, _, e1, _, _, e4⟩ := mem_reached.1 hb
    exact e4 (e1 ▸ eq ▸ ha)

/-! ## Catalog changes -/

/-- `AwardReached`: every participating counter awards what it reaches. -/
def catchUp (defs : List Tier) (s : State) : State :=
  { s with held := s.held ++
      (defs.filter fun t => t.threshold ≤ s.counter t.criteria ∧ t.id ∉ s.held).map Tier.id }

/--
**ENG-AWARD-3.** After the pass every reached tier is held, whatever definitions
the state was built under.
-/
theorem catchUp_complete (defs s) (t : Tier) (ht : t ∈ defs)
    (reached : t.threshold ≤ s.counter t.criteria) : t.id ∈ (catchUp defs s).held := by
  by_cases h : t.id ∈ s.held
  · exact List.mem_append_left _ h
  · refine List.mem_append_right _ (List.mem_map.2 ⟨t, List.mem_filter.2 ⟨ht, ?_⟩, rfl⟩)
    simp [reached, h]

end Proofs.Engine.Counting
