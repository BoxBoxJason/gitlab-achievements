/-!
# Ranges over a commit graph

Models `rangeEmails` (`internal/eventsapi/graph_range.go`). Commits are
naturals. The graph holds the commits `complete` admits, so every parent of one
is in it too, and `generation` exceeds the parents'.
-/
namespace Proofs.Events.CommitGraph

structure Graph where
  parents : Nat → List Nat
  generation : Nat → Nat
  older : ∀ c p, p ∈ parents c → generation p < generation c

variable (g : Graph)

/-- `x` is `h` or one of its ancestors. -/
inductive Reach (h : Nat) : Nat → Prop
  | refl : Reach h h
  | parent {c p} : Reach h c → p ∈ g.parents c → Reach h p

theorem Reach.trans {a b c} (h₁ : Reach g a b) (h₂ : Reach g b c) : Reach g a c := by
  induction h₂ with
  | refl => exact h₁
  | parent _ hp ih => exact .parent ih hp

theorem Reach.generation_le {a b} (h : Reach g a b) : g.generation b ≤ g.generation a ∧
    (g.generation b = g.generation a → a = b) := by
  induction h with
  | refl => exact ⟨Nat.le_refl _, fun _ => rfl⟩
  | parent _ hp ih =>
    have := g.older _ _ hp
    exact ⟨by omega, fun e => by omega⟩

structure State where
  fromAfter : Nat → Prop
  fromBefore : Nat → Prop
  visited : Nat → Prop

def queued (s : State) (x : Nat) : Prop := (s.fromAfter x ∨ s.fromBefore x) ∧ ¬ s.visited x

def start (before after : Nat) : State :=
  ⟨fun x => x = after, fun x => x = before, fun _ => False⟩

/-- One iteration: pop a queued commit of highest generation and pass its flags on. -/
def visit (s : State) (x : Nat) : State :=
  ⟨fun y => s.fromAfter y ∨ (y ∈ g.parents x ∧ s.fromAfter x),
   fun y => s.fromBefore y ∨ (y ∈ g.parents x ∧ s.fromBefore x),
   fun y => y = x ∨ s.visited y⟩

/-- The states the walk can be in, whichever commit the heap picks among equals. -/
inductive Walk (before after : Nat) : State → Prop
  | start : Walk before after (start before after)
  | step {s x} : Walk before after s → queued s x →
      (∀ y, queued s y → g.generation y ≤ g.generation x) → Walk before after (visit g s x)

structure Inv (before after : Nat) (s : State) : Prop where
  soundAfter : ∀ x, s.fromAfter x → Reach g after x
  soundBefore : ∀ x, s.fromBefore x → Reach g before x
  hasAfter : s.fromAfter after
  passed : ∀ v p, s.visited v → p ∈ g.parents v →
    (s.fromAfter v → s.fromAfter p) ∧ (s.fromBefore v → s.fromBefore p)
  order : ∀ v q, s.visited v → queued s q → g.generation q ≤ g.generation v
  frontier : ∀ n, Reach g before n →
    (s.visited n ∧ s.fromBefore n) ∨ ∃ q, queued s q ∧ s.fromBefore q ∧ Reach g q n
  collected : ∀ v, s.visited v → s.fromAfter v → ¬ s.fromBefore v → ¬ Reach g before v

theorem inv_start (before after) : Inv g before after (start before after) where
  soundAfter x h := by simp [start] at h; subst h; exact .refl
  soundBefore x h := by simp [start] at h; subst h; exact .refl
  hasAfter := rfl
  passed _ _ h _ := h.elim
  order _ _ h _ := h.elim
  frontier n h := Or.inr ⟨before, ⟨Or.inr rfl, fun h => h⟩, rfl, h⟩
  collected _ h _ _ := h.elim

/-- A walk never revisits, so its flags are final when a commit is popped. -/
theorem parent_unvisited {before after s x p} (i : Inv g before after s) (hq : queued s x)
    (hp : p ∈ g.parents x) : ¬ s.visited p ∧ p ≠ x := by
  have := g.older _ _ hp
  refine ⟨fun hv => ?_, fun e => ?_⟩
  · have := i.order p x hv hq; omega
  · subst e; omega

theorem inv_step {before after s x} (i : Inv g before after s) (hq : queued s x)
    (hmax : ∀ y, queued s y → g.generation y ≤ g.generation x) :
    Inv g before after (visit g s x) := by
  have pu := fun p hp => parent_unvisited g i (p := p) hq hp
  refine
    { soundAfter := ?_, soundBefore := ?_, hasAfter := Or.inl i.hasAfter, passed := ?_,
      order := ?_, frontier := ?_, collected := ?_ }
  · rintro y (h | ⟨hp, h⟩)
    · exact i.soundAfter y h
    · exact .parent (i.soundAfter x h) hp
  · rintro y (h | ⟨hp, h⟩)
    · exact i.soundBefore y h
    · exact .parent (i.soundBefore x h) hp
  · rintro v p (e | hv) hp
    · subst v
      exact ⟨fun h => Or.inr ⟨hp, h.elim id fun h => h.2⟩,
             fun h => Or.inr ⟨hp, h.elim id fun h => h.2⟩⟩
    · have old := i.passed v p hv hp
      have nx : v ∉ g.parents x := fun h => (pu v h).1 hv
      exact ⟨fun h => Or.inl (old.1 (h.elim id fun h => absurd h.1 nx)),
             fun h => Or.inl (old.2 (h.elim id fun h => absurd h.1 nx))⟩
  · rintro v q hv ⟨hf, hnv⟩
    simp only [visit, not_or] at hnv
    have hq' : g.generation q ≤ g.generation x := by
      by_cases hp : q ∈ g.parents x
      · have := g.older _ _ hp; omega
      · refine hmax q ⟨?_, hnv.2⟩
        rcases hf with (h | h) | (h | h)
        · exact Or.inl h
        · exact absurd h.1 hp
        · exact Or.inr h
        · exact absurd h.1 hp
    rcases hv with e | hv
    · subst v; exact hq'
    · exact Nat.le_trans hq' (i.order v x hv hq)
  · intro n hn
    rcases i.frontier n hn with ⟨hv, hb⟩ | ⟨q, hqq, hb, hr⟩
    · exact Or.inl ⟨Or.inr hv, Or.inl hb⟩
    by_cases e : q = x
    · subst q
      -- the popped commit was the witness: move to the parent leading to `n`
      have : n = x ∨ ∃ p, p ∈ g.parents x ∧ Reach g p n := by
        clear hn
        induction hr with
        | refl => exact Or.inl rfl
        | parent _ hp ih =>
          rcases ih with e | ⟨p, hp', hr'⟩
          · subst e; exact Or.inr ⟨_, hp, .refl⟩
          · exact Or.inr ⟨p, hp', .parent hr' hp⟩
      rcases this with e | ⟨p, hp, hr⟩
      · subst n; exact Or.inl ⟨Or.inl rfl, Or.inl hb⟩
      · have hpb : (visit g s x).fromBefore p := Or.inr ⟨hp, hb⟩
        exact Or.inr ⟨p, ⟨Or.inr hpb, by
          simp only [visit, not_or]; exact ⟨(pu p hp).2, (pu p hp).1⟩⟩, hpb, hr⟩
    · exact Or.inr ⟨q, ⟨Or.inr (Or.inl hb), by simp only [visit, not_or]; exact ⟨e, hqq.2⟩⟩,
        Or.inl hb, hr⟩
  · rintro v (e | hv) ha hb hr
    · subst v
      apply hb
      rcases i.frontier x hr with ⟨hv, _⟩ | ⟨q, hqq, hqb, hrq⟩
      · exact absurd hv hq.2
      have le := hmax q hqq
      have ⟨ge, eq⟩ := Reach.generation_le g hrq
      have : q = x := eq (by omega)
      exact Or.inl (this ▸ hqb)
    · have nx : v ∉ g.parents x := fun h => (pu v h).1 hv
      exact i.collected v hv (ha.elim id fun h => absurd h.1 nx)
        (fun h => hb (Or.inl h)) hr

theorem walk_inv {before after s} (w : Walk g before after s) : Inv g before after s := by
  induction w with
  | start => exact inv_start g _ _
  | step _ hq hmax ih => exact inv_step g ih hq hmax

/-- The loop's exit: no queued commit is reached from `after` alone. -/
def Done (s : State) : Prop := ∀ q, queued s q → s.fromAfter q → s.fromBefore q

/-- What the walk collects. -/
def Collected (s : State) (x : Nat) : Prop := s.visited x ∧ s.fromAfter x ∧ ¬ s.fromBefore x

/--
**GRAPH-1.** A finished walk collects exactly `before..after`: the commits
reachable from the new head and not from the old one.
-/
theorem range_exact {before after s} (w : Walk g before after s) (done : Done s) (x : Nat) :
    Collected s x ↔ Reach g after x ∧ ¬ Reach g before x := by
  have i := walk_inv g w
  constructor
  · rintro ⟨hv, ha, hb⟩
    exact ⟨i.soundAfter x ha, i.collected x hv ha hb⟩
  · rintro ⟨ha, hb⟩
    have nb : ¬ s.fromBefore x := fun h => hb (i.soundBefore x h)
    have key : ∀ n, Reach g after n → ¬ Reach g before n → s.visited n ∧ s.fromAfter n := by
      intro n hn
      induction hn with
      | refl =>
        intro hnb
        have nb' : ¬ s.fromBefore after := fun h => hnb (i.soundBefore _ h)
        refine ⟨Classical.byContradiction fun hv => ?_, i.hasAfter⟩
        exact nb' (done after ⟨Or.inl i.hasAfter, hv⟩ i.hasAfter)
      | @parent c p _ hp ih =>
        intro hnb
        have cnb : ¬ Reach g before c := fun h => hnb (.parent h hp)
        obtain ⟨hv, ha⟩ := ih cnb
        have pa := (i.passed c p hv hp).1 ha
        have nb' : ¬ s.fromBefore p := fun h => hnb (i.soundBefore _ h)
        refine ⟨Classical.byContradiction fun hv => ?_, pa⟩
        exact nb' (done p ⟨Or.inl pa, hv⟩ pa)
    obtain ⟨hv, haf⟩ := key x ha hb
    exact ⟨hv, haf, nb⟩

/--
**GRAPH-2.** The walk terminates: each step visits a new commit among those
reachable from the two heads.
-/
theorem step_visits_new {before after s x} (w : Walk g before after s) (hq : queued s x) :
    ¬ s.visited x ∧ (Reach g after x ∨ Reach g before x) :=
  ⟨hq.2, hq.1.imp ((walk_inv g w).soundAfter x) ((walk_inv g w).soundBefore x)⟩

/--
**GRAPH-3.** `reach` never meets an already visited commit, so its `visited`
refusal cannot fire.
-/
theorem never_reflags_visited {before after s x p} (w : Walk g before after s) (hq : queued s x)
    (hp : p ∈ g.parents x) : ¬ s.visited p :=
  (parent_unvisited g (walk_inv g w) hq hp).1

/-! ## `computeGenerations` -/

/-- The value the post-order pass assigns a commit once its parents have theirs. -/
def assign (gen : Nat → Nat) (parents : List Nat) : Nat :=
  parents.foldl (fun acc p => max acc (gen p + 1)) 1

theorem foldl_max_ge (gen : Nat → Nat) (l : List Nat) (a : Nat) :
    a ≤ l.foldl (fun acc p => max acc (gen p + 1)) a ∧
    ∀ p ∈ l, gen p < l.foldl (fun acc p => max acc (gen p + 1)) a := by
  induction l generalizing a with
  | nil => simp
  | cons x xs ih =>
    have := ih (max a (gen x + 1))
    refine ⟨Nat.le_trans (Nat.le_max_left _ _) this.1, fun p hp => ?_⟩
    rcases List.mem_cons.1 hp with e | hp
    · subst e
      exact Nat.lt_of_lt_of_le (Nat.lt_succ_self _) (Nat.le_trans (Nat.le_max_right _ _) this.1)
    · exact this.2 p hp

/-- **GRAPH-4.** A commit's generation exceeds its parents', and is never the unset value 0. -/
theorem generation_exceeds_parents (gen parents) :
    0 < assign gen parents ∧ ∀ p ∈ parents, gen p < assign gen parents :=
  ⟨(foldl_max_ge gen parents 1).1, (foldl_max_ge gen parents 1).2⟩

end Proofs.Events.CommitGraph
