/-!
# Queue shutdown

Models `Enqueue`, `work`, `drain` and `Shutdown`
(`internal/webhook/queue.go`, `queue_worker.go`) with one producer and one
worker.
-/
namespace Proofs.Webhook.Queue

structure State where
  closed : Bool
  /-- The producer passed the `done` check and has not sent yet. -/
  sending : Bool
  buffered : Nat
  workerExited : Bool
  accepted : Nat
  processed : Nat

inductive Step : State → State → Prop
  | check {s} : s.closed = false → Step s { s with sending := true }
  /-- `select` may pick the send even once `done` is closed. -/
  | send {s} : s.sending = true → Step s { s with sending := false, buffered := s.buffered + 1, accepted := s.accepted + 1 }
  | close {s} : Step s { s with closed := true }
  | work {s} : s.workerExited = false → 0 < s.buffered →
      Step s { s with buffered := s.buffered - 1, processed := s.processed + 1 }
  | exit {s} : s.closed = true → s.buffered = 0 → Step s { s with workerExited := true }

inductive Reachable : State → Prop
  | start : Reachable ⟨false, false, 0, false, 0, 0⟩
  | step {s t} : Reachable s → Step s t → Reachable t

/-- **QUEUE-1.** Nothing accepted is lost or duplicated while it waits. -/
theorem conserved {s} (h : Reachable s) : s.accepted = s.processed + s.buffered := by
  induction h with
  | start => rfl
  | step _ st ih => cases st <;> simp_all <;> omega

/--
**QUEUE-3.** With no producer in flight when the queue closes, as after a
successful `http.Server.Shutdown`, an exited worker has evaluated everything.
-/
def Quiescent (s : State) : Prop := s.closed = true → s.sending = false

inductive Orderly : State → Prop
  | start : Orderly ⟨false, false, 0, false, 0, 0⟩
  | step {s t} : Orderly s → Step s t → Quiescent t → Orderly t

theorem reachable {s} (h : Orderly s) : Reachable s := by
  induction h with
  | start => exact .start
  | step _ st _ ih => exact .step ih st

theorem orderly_quiescent {s} (h : Orderly s) : Quiescent s := by
  cases h with
  | start => intro h; rfl
  | step _ _ q => exact q

theorem orderly_drains {s} (h : Orderly s) :
    s.workerExited = true → s.closed = true ∧ s.processed = s.accepted := by
  induction h with
  | start => intro h; simp at h
  | @step a b prev st q ih =>
    have q0 := orderly_quiescent prev
    cases st with
    | check h => intro e; have := (ih e).1; simp [h] at this
    | send h => intro e; have := q0 (ih e).1; simp [h] at this
    | close => intro e; exact ⟨rfl, (ih e).2⟩
    | work h _ => intro e; simp [h] at e
    | exit hc hb =>
      intro _
      have := conserved (reachable prev)
      exact ⟨hc, show a.processed = a.accepted by omega⟩

end Proofs.Webhook.Queue
