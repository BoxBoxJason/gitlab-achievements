/-!
# Dedup keys

Models the keys built by `internal/webhook` and `internal/eventsapi`. Strings
are lists of characters; `':'` separates fields.
-/
namespace Proofs.Events.DedupKeys

abbrev Str := List Char

def join : List Str → Str
  | [] => []
  | [f] => f
  | f :: fs => f ++ ':' :: join fs

theorem split_first {a b c d : Str} (ha : ':' ∉ a) (hc : ':' ∉ c)
    (h : a ++ ':' :: b = c ++ ':' :: d) : a = c ∧ b = d := by
  induction a generalizing c with
  | nil =>
    cases c with
    | nil => exact ⟨rfl, by simpa using h⟩
    | cons x c => simp at h hc; exact absurd h.1 hc.1
  | cons x a ih =>
    cases c with
    | nil => simp at h ha; exact absurd h.1.symm ha.1
    | cons y c =>
      simp only [List.cons_append, List.cons.injEq, List.mem_cons, not_or] at h ha hc
      obtain ⟨e1, e2⟩ := ih ha.2 hc.2 h.2
      exact ⟨by rw [h.1, e1], e2⟩

/--
**KEY-1.** A key determines its fields, given the same number of them and no
`':'` inside one (git forbids it in ref names; IDs, SHAs and tags cannot hold it).
-/
theorem join_injective : ∀ {xs ys : List Str}, xs.length = ys.length →
    (∀ f ∈ xs, ':' ∉ f) → (∀ f ∈ ys, ':' ∉ f) → join xs = join ys → xs = ys
  | [], [], _, _, _, _ => rfl
  | [x], [y], _, _, _, h => by simpa [join] using h
  | x :: x' :: xs, y :: y' :: ys, hl, hx, hy, h => by
    simp only [join] at h
    obtain ⟨e, rest⟩ := split_first (hx x (by simp)) (hy y (by simp)) h
    have := join_injective (xs := x' :: xs) (ys := y' :: ys) (by simpa using hl)
      (fun f hf => hx f (List.mem_cons_of_mem _ hf)) (fun f hf => hy f (List.mem_cons_of_mem _ hf)) rest
    rw [e, this]

/-- **KEY-2.** Keys of different families never collide: their first fields differ. -/
theorem family_disjoint {f g b d : Str} (hf : ':' ∉ f) (hg : ':' ∉ g) (h : f ≠ g) :
    f ++ ':' :: b ≠ g ++ ':' :: d :=
  fun e => h (split_first hf hg e).1

def qualified : Str := "refs/".toList
def branchPrefix : Str := "refs/heads/".toList

/-- `pushDedupKey`'s ref, from the short name `push_data` carries. -/
def apiRef (short : Str) : Str :=
  if qualified.isPrefixOf short then short else branchPrefix ++ short

/-- The webhook payload's ref. -/
def hookRef (short : Str) : Str := branchPrefix ++ short

/-- **KEY-3.** Both producers name a branch alike when its short name does not start with `refs/`. -/
theorem refs_agree (short : Str) (h : qualified.isPrefixOf short = false) :
    apiRef short = hookRef short := by
  simp [apiRef, hookRef, h]

/-- A push as GitLab performs it. `seq` tells two pushes apart. -/
structure Push where
  seq : Nat
  project : Nat
  ref : Str
  after : Str

def key (p : Push) : Nat × Str × Str := (p.project, p.ref, p.after)

/--
**KEY-6.** Keys do identify pushes while a ref never returns to a SHA it has
already been pushed to.
-/
theorem unique_without_revisits (ps : List Push) (h : (ps.map key).Nodup)
    (p q : Push) (hp : p ∈ ps) (hq : q ∈ ps) (e : key p = key q) : p = q := by
  induction ps with
  | nil => simp at hp
  | cons x xs ih =>
    simp only [List.map_cons, List.nodup_cons, List.mem_map, not_exists, not_and] at h
    simp only [List.mem_cons] at hp hq
    rcases hp with hp | hp <;> rcases hq with hq | hq
    · rw [hp, hq]
    · subst hp; exact absurd e.symm (h.1 q hq)
    · subst hq; exact absurd e (h.1 p hp)
    · exact ih h.2 hp hq

end Proofs.Events.DedupKeys
