/-!
# Queue shutdown

Models `Enqueue`, `work`, `drain` and `Shutdown`
(`internal/webhook/queue.go`, `queue_worker.go`) with one producer and one
worker.
-/
namespace Proofs.Webhook.Queue

structure State where
  closed : Bool
  /-- No producer can send any more. -/
  sealed : Bool
  /-- The producer holds `intake`, having passed the `done` check. -/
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
  /-- `Shutdown` takes `intake` exclusively, so no send is in flight. -/
  | sealing {s} : s.closed = true → s.sending = false → Step s { s with sealed := true }
  | work {s} : s.workerExited = false → 0 < s.buffered →
      Step s { s with buffered := s.buffered - 1, processed := s.processed + 1 }
  | exit {s} : s.sealed = true → s.buffered = 0 → Step s { s with workerExited := true }

inductive Reachable : State → Prop
  | start : Reachable ⟨false, false, false, 0, false, 0, 0⟩
  | step {s t} : Reachable s → Step s t → Reachable t

/-- **QUEUE-1.** Nothing accepted is lost or duplicated while it waits. -/
theorem conserved {s} (h : Reachable s) : s.accepted = s.processed + s.buffered := by
  induction h with
  | start => rfl
  | step _ st ih => cases st <;> simp_all <;> omega

structure Inv (s : State) : Prop where
  sealedQuiet : s.sealed = true → s.closed = true ∧ s.sending = false
  exitedEmpty : s.workerExited = true → s.sealed = true ∧ s.buffered = 0

theorem invariant {s} (h : Reachable s) : Inv s := by
  induction h with
  | start => exact ⟨by simp, by simp⟩
  | @step a b _ st ih =>
    obtain ⟨q, e⟩ := ih
    cases st with
    | check h =>
      refine ⟨fun hs => ?_, e⟩
      have := (q hs).1; simp [h] at this
    | send h =>
      refine ⟨fun hs => ?_, fun he => ?_⟩
      · have := (q hs).2; simp [h] at this
      · have := (q (e he).1).2; simp [h] at this
    | close => exact ⟨fun hs => ⟨rfl, (q hs).2⟩, e⟩
    | sealing hc hs => exact ⟨fun _ => ⟨hc, hs⟩, fun he => ⟨rfl, (e he).2⟩⟩
    | work hw _ => exact ⟨q, fun he => by simp [hw] at he⟩
    | exit hs hb => exact ⟨q, fun _ => ⟨hs, hb⟩⟩

/-- **QUEUE-2.** Once the worker exits, everything `Enqueue` accepted has been evaluated. -/
theorem drains {s} (h : Reachable s) (exited : s.workerExited = true) : s.processed = s.accepted := by
  have := conserved h
  have := ((invariant h).exitedEmpty exited).2
  omega

end Proofs.Webhook.Queue
