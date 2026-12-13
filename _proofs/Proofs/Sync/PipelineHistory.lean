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

/-- The reconciliation and webhook answer: the newest finished of the 50 below. -/
def lookup (h : List Pipeline) (id : Nat) : Option Bool := ((below id h).take 50).findSome? (·.outcome)

/-- The backfill answer: the last finished pipeline it listed before. -/
def walked (h : List Pipeline) (id : Nat) : Option Bool := (below id h).findSome? (·.outcome)

/-- **PIPE-2.** Both agree over the same history with under 50 pipelines below. -/
theorem agree (h id) (short : (below id h).length ≤ 50) : lookup h id = walked h id := by
  rw [lookup, walked, List.take_of_length_le short]

end Proofs.Sync.PipelineHistory
