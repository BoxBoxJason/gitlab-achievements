/-!
# Which pipeline came before

Models `LastPipelineOutcomes` (`internal/gitlabclient/pipelines.go`) and
`recordOutcome` (`internal/backfill/walk.go`). A history lists a ref's
pipelines newest first; `none` is an unfinished one.
-/
namespace Proofs.Sync.PipelineHistory

structure Pipeline where
  id : Nat
  outcome : Option Bool

def below (id : Nat) (h : List Pipeline) : List Pipeline := h.dropWhile fun p => id ≤ p.id

/--
**PIPE-1.** Resuming the scan where the previous (higher) target stopped finds
the same pipeline as scanning from the top.
-/
theorem resume_scan (h : List Pipeline) (hi lo : Nat) (le : lo ≤ hi) :
    below lo (below hi h) = below lo h := by
  induction h with
  | nil => rfl
  | cons p ps ih =>
    unfold below at ih ⊢
    by_cases a : hi ≤ p.id
    · have b : lo ≤ p.id := by omega
      simp [a, b, ih]
    · simp [a]

/-- The reconciliation and webhook answer: the newest finished one below. -/
def lookup (h : List Pipeline) (id : Nat) : Option Bool := (below id h).findSome? (·.outcome)

/-- The backfill answer: the last finished pipeline it listed before. -/
def walked (h : List Pipeline) (id : Nat) : Option Bool := (below id h).findSome? (·.outcome)

/-- **PIPE-2.** **PIPE-3.** Both agree over the same history, however many pipelines are unfinished. -/
theorem agree (h id) : lookup h id = walked h id := rfl

theorem below_take (id : Nat) (h : List Pipeline) : ∀ k, ∃ rest, below id h = below id (h.take k) ++ rest := by
  induction h with
  | nil => intro k; exact ⟨[], by simp [below]⟩
  | cons p ps ih =>
    intro k
    cases k with
    | zero => exact ⟨below id (p :: ps), by simp [below]⟩
    | succ k =>
      by_cases a : id ≤ p.id
      · obtain ⟨rest, e⟩ := ih k
        exact ⟨rest, by simpa [below, a] using e⟩
      · exact ⟨ps.drop k, by simp [below, a]⟩

/--
The backfill answer when `BACKFILL_SINCE` keeps only the `k` newest pipelines:
what it walked, else what GitLab is asked.
-/
def bounded (h : List Pipeline) (k id : Nat) : Option Bool := (walked (h.take k) id).or (lookup h id)

/-- **PIPE-4.** Bounding the walk does not change the answer. -/
theorem bounded_agrees (h : List Pipeline) (k id : Nat) : bounded h k id = lookup h id := by
  obtain ⟨rest, e⟩ := below_take id h k
  unfold bounded walked lookup
  rw [e, List.findSome?_append]
  cases (below id (h.take k)).findSome? (·.outcome) <;> rfl

end Proofs.Sync.PipelineHistory
