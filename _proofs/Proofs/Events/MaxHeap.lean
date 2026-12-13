/-!
# The binary max-heap

Models `maxHeap` (`internal/eventsapi/graph_heap.go`). Items are identified
with their keys; the array is a function over indices below `n`.
-/
namespace Proofs.Events.MaxHeap

def par (i : Nat) : Nat := (i - 1) / 2

def swap (h : Nat → Int) (i j : Nat) : Nat → Int :=
  fun k => if k = i then h j else if k = j then h i else h k

/-- Every item is at most its parent. -/
def Heap (h : Nat → Int) (n : Nat) : Prop := ∀ i, 0 < i → i < n → h i ≤ h (par i)

/-- **HEAP-1.** The root of a heap is its largest item. -/
theorem root_max {h n} (hh : Heap h n) : ∀ i, i < n → h i ≤ h 0 := by
  intro i
  induction i using Nat.strongRecOn with
  | ind i ih =>
    intro hi
    by_cases h0 : i = 0
    · subst h0; exact Int.le_refl _
    have hp : par i < i := by unfold par; omega
    exact Int.le_trans (hh i (by omega) hi) (ih _ hp (by omega))

/-- A heap but for item `c`, whose children already fit under `c`'s parent. -/
structure Up (h : Nat → Int) (n c : Nat) : Prop where
  rest : ∀ i, 0 < i → i < n → i ≠ c → h i ≤ h (par i)
  grand : ∀ i, 0 < i → i < n → par i = c → 0 < c → h i ≤ h (par c)

/-- The sift-up loop of `push`. -/
def siftUp (h : Nat → Int) (c : Nat) : Nat → Int :=
  if _hc : 0 < c then
    if h c ≤ h (par c) then h else siftUp (swap h (par c) c) (par c)
  else h
termination_by c
decreasing_by unfold par; omega

theorem up_step {h n c} (u : Up h n c) (hc : 0 < c) (hn : c < n) (gt : h (par c) < h c) :
    Up (swap h (par c) c) n (par c) := by
  have pc : par c < c := by unfold par; omega
  constructor
  · intro i hi hin hne
    by_cases e : i = c
    · subst i
      have a : swap h (par c) c c = h (par c) := by
        simp only [swap]; rw [ite_eq_right (by omega)]; simp
      have b : swap h (par c) c (par c) = h c := by simp [swap]
      rw [a, b]; omega
    have a : swap h (par c) c i = h i := by simp [swap, hne, e]
    rw [a]
    by_cases e1 : par i = par c
    · have b : swap h (par c) c (par i) = h c := by simp [swap, e1]
      have := u.rest i hi hin e
      rw [e1] at this
      rw [b]; omega
    by_cases e2 : par i = c
    · have b : swap h (par c) c (par i) = h (par c) := by
        simp only [swap]; rw [ite_eq_right e1, ite_eq_left e2]
      rw [b]; exact u.grand i hi hin e2 hc
    have b : swap h (par c) c (par i) = h (par i) := by simp [swap, e1, e2]
    rw [b]; exact u.rest i hi hin e
  · intro i hi hin hpar hp
    have ppc : par (par c) < par c := by unfold par at hp ⊢; omega
    have g : swap h (par c) c (par (par c)) = h (par (par c)) := by
      simp only [swap]; rw [ite_eq_right (by omega), ite_eq_right (by omega)]
    have top := u.rest (par c) hp (by omega) (by omega)
    rw [g]
    by_cases e : i = c
    · subst i
      have a : swap h (par c) c c = h (par c) := by
        simp only [swap]; rw [ite_eq_right (by omega)]; simp
      rw [a]; exact top
    have ne : i ≠ par c := by
      intro e'; subst e'; unfold par at hpar hp hi; omega
    have a : swap h (par c) c i = h i := by simp [swap, ne, e]
    have := u.rest i hi hin e
    rw [hpar] at this
    rw [a]; exact Int.le_trans this top

theorem siftUp_heap (n : Nat) : ∀ c h, c < n → Up h n c → Heap (siftUp h c) n := by
  intro c
  induction c using Nat.strongRecOn with
  | ind c ih =>
    intro h hn u
    rw [siftUp]
    split
    · rename_i hc
      split
      · rename_i le
        intro i hi hin
        by_cases e : i = c
        · subst e; exact le
        · exact u.rest i hi hin e
      · rename_i gt
        have pc : par c < c := by unfold par; omega
        exact ih _ pc _ (by omega) (up_step u hc hn (by omega))
    · intro i hi hin
      exact u.rest i hi hin (by omega)

/-- **HEAP-2.** `push` preserves the heap. -/
theorem push_heap {h n} (hh : Heap h n) (x : Int) :
    Heap (siftUp (fun k => if k = n then x else h k) n) (n + 1) := by
  refine siftUp_heap _ _ _ (by omega) ⟨fun i hi hin hne => ?_, fun i hi hin hpar hc => ?_⟩
  · have : par i < i := by unfold par; omega
    rw [ite_eq_right hne, ite_eq_right (by omega)]; exact hh i hi (by omega)
  · unfold par at hpar; omega

/-- A heap but for the items under `p`, which already fit under `p`'s parent. -/
structure Down (h : Nat → Int) (n p : Nat) : Prop where
  rest : ∀ i, 0 < i → i < n → par i ≠ p → h i ≤ h (par i)
  grand : ∀ i, 0 < i → i < n → par i = p → 0 < p → h i ≤ h (par p)

/-- The largest of `p` and its children, as `pop` picks it. -/
def largest (h : Nat → Int) (n p : Nat) : Nat :=
  let a := if 2 * p + 1 < n ∧ h p < h (2 * p + 1) then 2 * p + 1 else p
  if 2 * p + 2 < n ∧ h a < h (2 * p + 2) then 2 * p + 2 else a

theorem largest_spec (h n p) :
    (largest h n p = p ∨ (p < largest h n p ∧ largest h n p < n ∧ par (largest h n p) = p)) ∧
    h p ≤ h (largest h n p) ∧
    ∀ i, 0 < i → i < n → par i = p → h i ≤ h (largest h n p) := by
  have children : ∀ i, 0 < i → par i = p → i = 2 * p + 1 ∨ i = 2 * p + 2 := by
    intro i hi e; unfold par at e; omega
  have l : par (2 * p + 1) = p := by unfold par; omega
  have r : par (2 * p + 2) = p := by unfold par; omega
  unfold largest
  dsimp only
  by_cases h1 : 2 * p + 1 < n ∧ h p < h (2 * p + 1)
  · rw [ite_eq_left h1]
    by_cases h2 : 2 * p + 2 < n ∧ h (2 * p + 1) < h (2 * p + 2)
    · rw [ite_eq_left h2]
      refine ⟨Or.inr ⟨by omega, h2.1, r⟩, by omega, fun i hi _ e => ?_⟩
      rcases children i hi e with e | e <;> subst e <;> omega
    · rw [ite_eq_right h2]
      refine ⟨Or.inr ⟨by omega, h1.1, l⟩, by omega, fun i hi hin e => ?_⟩
      rcases children i hi e with e | e <;> subst e
      · omega
      · exact Int.not_lt.1 fun c => h2 ⟨hin, c⟩
  · rw [ite_eq_right h1]
    by_cases h2 : 2 * p + 2 < n ∧ h p < h (2 * p + 2)
    · rw [ite_eq_left h2]
      refine ⟨Or.inr ⟨by omega, h2.1, r⟩, by omega, fun i hi hin e => ?_⟩
      rcases children i hi e with e | e <;> subst e
      · have : h (2 * p + 1) ≤ h p := Int.not_lt.1 fun c => h1 ⟨hin, c⟩
        omega
      · omega
    · rw [ite_eq_right h2]
      refine ⟨Or.inl rfl, Int.le_refl _, fun i hi hin e => ?_⟩
      rcases children i hi e with e | e <;> subst e
      · exact Int.not_lt.1 fun c => h1 ⟨hin, c⟩
      · exact Int.not_lt.1 fun c => h2 ⟨hin, c⟩

/-- The sift-down loop of `pop`. -/
def siftDown (h : Nat → Int) (n p : Nat) : Nat → Int :=
  if _hl : p < largest h n p ∧ largest h n p < n then
    siftDown (swap h p (largest h n p)) n (largest h n p)
  else h
termination_by n - p
decreasing_by omega

theorem siftDown_heap (n : Nat) : ∀ k p h, n - p = k → Down h n p → Heap (siftDown h n p) n := by
  intro k
  induction k using Nat.strongRecOn with
  | ind k ih =>
    intro p h hk d
    obtain ⟨shape, ge, kids⟩ := largest_spec h n p
    rw [siftDown]
    split
    · rename_i hl
      have hpar : par (largest h n p) = p := by
        rcases shape with e | ⟨_, _, e⟩
        · omega
        · exact e
      generalize hm : largest h n p = m at hl hpar ge kids ⊢
      refine ih (n - m) (by omega) m _ rfl ⟨fun i hi hin hne => ?_, fun i hi hin hpi _ => ?_⟩
      · by_cases e : i = m
        · subst e
          have a : swap h p i i = h p := by
            simp only [swap]; rw [ite_eq_right (by omega)]; simp
          have b : swap h p i (par i) = h i := by simp [swap, hpar]
          rw [a, b]; exact ge
        by_cases e' : i = p
        · subst i
          have pp : par p < p := by unfold par; omega
          have a : swap h p m p = h m := by simp [swap]
          have b : swap h p m (par p) = h (par p) := by
            simp only [swap]; rw [ite_eq_right (by omega), ite_eq_right (by omega)]
          rw [a, b]; exact d.grand m (by omega) hl.2 hpar hi
        have a : swap h p m i = h i := by simp [swap, e, e']
        rw [a]
        by_cases e1 : par i = p
        · have b : swap h p m (par i) = h m := by simp [swap, e1]
          rw [b]; exact kids i hi hin e1
        have b : swap h p m (par i) = h (par i) := by simp [swap, e1, hne]
        rw [b]; exact d.rest i hi hin e1
      · have mi : m < i := by unfold par at hpi; omega
        have a : swap h p m i = h i := by
          simp only [swap]; rw [ite_eq_right (by omega), ite_eq_right (by omega)]
        have b : swap h p m (par m) = h m := by simp [swap, hpar]
        have := d.rest i hi hin (by omega)
        rw [hpi] at this
        rw [a, b]; exact this
    · rename_i hl
      have e : largest h n p = p := by
        rcases shape with e | ⟨a, b, _⟩
        · exact e
        · exact absurd ⟨a, b⟩ hl
      intro i hi hin
      by_cases e1 : par i = p
      · have := kids i hi hin e1; rw [e] at this; rw [e1]; exact this
      · exact d.rest i hi hin e1

/-- **HEAP-3.** `pop` (move the last item to the root and sift it down) preserves the heap. -/
theorem pop_heap {h n} (hh : Heap h (n + 1)) :
    Heap (siftDown (fun k => if k = 0 then h n else h k) n 0) n := by
  refine siftDown_heap n _ 0 _ rfl ⟨fun i hi hin hne => ?_, fun _ _ _ _ h0 => absurd h0 (by omega)⟩
  rw [ite_eq_right (by omega), ite_eq_right hne]
  exact hh i hi (by omega)

/--
**HEAP-4.** Sifting only swaps items, so `push` and `pop` neither lose nor
invent any.
-/
theorem swap_permutes (h : Nat → Int) (i j : Nat) :
    ∃ σ : Nat → Nat, (∀ k, σ (σ k) = k) ∧ swap h i j = h ∘ σ := by
  refine ⟨fun k => if k = i then j else if k = j then i else k, fun k => ?_, ?_⟩
  · dsimp only
    by_cases a : k = i
    · subst k; by_cases b : j = i <;> simp [b]
    by_cases b : k = j
    · subst k; simp [a]
    simp [a, b]
  · funext k; simp only [swap, Function.comp]; split
    · rfl
    · split <;> rfl

end Proofs.Events.MaxHeap
