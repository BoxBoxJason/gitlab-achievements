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

/--
**KEY-7.** Keys with different numbers of fields never collide, so an activity
keyed by appending its kind to another's key is never taken for it.
-/
theorem lengths_disjoint : ∀ {xs ys : List Str}, xs ≠ [] → ys ≠ [] →
    (∀ f ∈ xs, ':' ∉ f) → (∀ f ∈ ys, ':' ∉ f) → xs.length ≠ ys.length → join xs ≠ join ys
  | [], _, h, _, _, _, _ => absurd rfl h
  | _ :: _, [], _, h, _, _, _ => absurd rfl h
  | [_], [_], _, _, _, _, hl => absurd rfl hl
  | [x], y :: y' :: ys, _, _, hx, _, _ => fun e => by
    have : ':' ∈ x := by simp only [join] at e; rw [e]; simp
    exact hx x (by simp) this
  | x :: x' :: xs, [y], _, _, _, hy, _ => fun e => by
    have : ':' ∈ y := by simp only [join] at e; rw [← e]; simp
    exact hy y (by simp) this
  | x :: x' :: xs, y :: y' :: ys, _, _, hx, hy, hl => fun e => by
    simp only [join] at e
    exact lengths_disjoint (xs := x' :: xs) (ys := y' :: ys) (by simp) (by simp)
      (fun f hf => hx f (List.mem_cons_of_mem _ hf)) (fun f hf => hy f (List.mem_cons_of_mem _ hf))
      (by simpa using hl) (split_first (hx x (by simp)) (hy y (by simp)) e).2

/-- **KEY-2.** Keys of different families never collide: their first fields differ. -/
theorem family_disjoint {f g b d : Str} (hf : ':' ∉ f) (hg : ':' ∉ g) (h : f ≠ g) :
    f ++ ':' :: b ≠ g ++ ':' :: d :=
  fun e => h (split_first hf hg e).1

/-- The last `'/'`-separated segment of a URL, as `vulnerabilityID` reads it. -/
def lastSegment (url : Str) : Str := (url.reverse.takeWhile (· ≠ '/')).reverse

/--
**KEY-8.** The ID read from a vulnerability's URL is the one GitLab wrote
there, whatever the path before it: renaming the project changes no key.
-/
theorem vulnerability_id_of_url (path id : Str) (h : '/' ∉ id) :
    lastSegment (path ++ '/' :: id) = id := by
  have all : ∀ c ∈ id.reverse, (decide (c ≠ '/')) = true := by
    intro c hc
    have : c ∈ id := by simpa using hc
    exact decide_eq_true fun e => h (e ▸ this)
  unfold lastSegment
  rw [List.reverse_append, List.reverse_cons, List.append_assoc,
    List.takeWhile_append_of_pos all]
  simp

/-- **KEY-9.** So two vulnerabilities share a key only when they are the same one. -/
theorem vulnerability_key_injective (p q id id' : Str) (h : '/' ∉ id) (h' : '/' ∉ id')
    (e : lastSegment (p ++ '/' :: id) = lastSegment (q ++ '/' :: id')) : id = id' := by
  rwa [vulnerability_id_of_url p id h, vulnerability_id_of_url q id' h'] at e

/-- The first field of every key the app builds. -/
def families : List Str :=
  ["push", "tag_push", "release", "merge_request", "discussion", "issue", "vulnerability",
   "milestone", "note", "pipeline", "job", "deployment", "emoji", "wiki_page"].map String.toList

/-- **KEY-10.** Families are told apart by that field, which holds no `':'`, as KEY-2 asks. -/
theorem families_distinct : families.Nodup ∧ ∀ f ∈ families, ':' ∉ f := by decide

def branchPrefix : Str := "refs/heads/".toList

/-- `pushDedupKey`'s ref, from the short name `push_data` carries. -/
def apiRef (short : Str) : Str := branchPrefix ++ short

/-- The webhook payload's ref, which GitLab shortens by removing this prefix. -/
def hookRef (short : Str) : Str := branchPrefix ++ short

/-- **KEY-3.** Both producers name a branch alike. -/
theorem refs_agree (short : Str) : apiRef short = hookRef short := rfl

/-- **KEY-4.** Including a branch whose own name looks like a ref. -/
theorem refs_like_names_agree : apiRef "refs/x".toList = hookRef "refs/x".toList := rfl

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
