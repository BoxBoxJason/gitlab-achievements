/-!
# Reconciliation window and watermark

Models `window`, `markCompleted` and `walkProject` (`internal/reconcile`), and
`Walk.Events` (`internal/eventsapi/walk.go`). Instants are seconds.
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

/-! ## Skipped project phases -/

/-- One project phase. `readTo` is the instant everything before which was read. -/
structure Phase where
  watermark : Int
  unread : Option Int
  readTo : Int

/-- Where a pass whose window opens at `window` reads this phase from. -/
def from' (p : Phase) (window : Int) : Int := p.unread.elim window (min window)

/-- A completed pass starting at `now`, the phase either read or skipped. -/
def pass (p : Phase) (window now : Int) (read : Bool) : Phase :=
  if read then ⟨now, none, now⟩ else ⟨now, some (from' p window), p.readTo⟩

/-- What has not been read is at or after the retry record, else the watermark. -/
def Covered (p : Phase) : Prop := p.unread.getD (p.watermark - slack) ≤ p.readTo

/--
**REC-4.** Skipping never opens a gap: every pass reads from no later than what
was last read, and the next one will too.
-/
theorem no_gap (p : Phase) (window now : Int) (read : Bool) (h : Covered p)
    (w : window ≤ p.watermark - slack) :
    from' p window ≤ p.readTo ∧ Covered (pass p window now read) := by
  have start : from' p window ≤ p.readTo := by
    unfold from' Covered at *
    cases e : p.unread with
    | none => simp [e] at h ⊢; omega
    | some s => simp [e] at h ⊢; omega
  refine ⟨start, ?_⟩
  unfold pass Covered
  cases read
  · exact start
  · simp [slack]; omega

/-! ## The day-granular `after` filter -/

def date (instant offset : Int) : Int := (instant + offset) / 86400

/--
**REC-5.** `after = date(since) - 1`, strictly after which GitLab returns, covers
every event of the window. Assumes GitLab evaluates `after` on UTC dates.
-/
theorem after_covers_utc (s e : Int) (h : s ≤ e) : date s 0 - 1 < date e 0 := by
  unfold date; omega

/-- The date the app sends: `since.UTC()`, whatever offset `since` carries. -/
def requested (instant _serverOffset : Int) : Int := date instant 0 - 1

/-- **REC-6.** The filter covers the window in any server time zone. -/
theorem after_covers_any_zone (s e offset : Int) (h : s ≤ e) : requested s offset < date e 0 :=
  after_covers_utc s e h

end Proofs.Sync.Reconcile
