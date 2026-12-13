/-!
# Reconciliation window and watermark

Models `window`, `markCompleted`, `walkProject` and `walkProjectEvents`
(`internal/reconcile`). Instants are seconds.
-/
namespace Proofs.Sync.Reconcile

def slack : Int := 3600

def since (now lookback : Int) : Option Int → Int
  | none => now - lookback
  | some done => min (now - lookback) (done - slack)

/-- **REC-1.** A pass covers at least the look-back, and everything since the last successful pass. -/
theorem window_covers (now lookback) (done : Option Int) :
    since now lookback done ≤ now - lookback ∧
    ∀ d, done = some d → since now lookback done ≤ d - slack := by
  cases done with
  | none => simp [since]
  | some d => simp [since]; omega

/-- **REC-2.** With look-back over interval, on-time passes overlap (`validateReconcile`). -/
theorem passes_overlap (start interval lookback : Int) (h : interval < lookback) (done) :
    since (start + interval) lookback done < start := by
  have := (window_covers (start + interval) lookback done).1
  omega

/-- A pass saves its start as the watermark when no project failed fatally. -/
inductive Outcome | read | skipped | fatal
  deriving DecidableEq

def advances (projects : List Outcome) : Bool := projects.all (· ≠ .fatal)

/-- **REC-3.** The watermark does not advance past a failure that stops the pass. -/
theorem fatal_keeps_watermark (ps) (h : Outcome.fatal ∈ ps) : advances ps = false := by
  simp only [advances, List.all_eq_false]; exact ⟨_, h, by simp⟩

/-! ## The day-granular `after` filter -/

def date (instant offset : Int) : Int := (instant + offset) / 86400

/--
**REC-5.** `after = date(since) - 1`, strictly after which GitLab returns, covers
every event of the window when the app formats `since` in UTC. Assumes GitLab
evaluates `after` on UTC dates.
-/
theorem after_covers_utc (s e : Int) (h : s ≤ e) : date s 0 - 1 < date e 0 := by
  unfold date; omega

end Proofs.Sync.Reconcile
