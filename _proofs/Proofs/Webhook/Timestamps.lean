/-!
# Webhook timestamps

Models `parseActionTime` and `mergedFast` (`internal/webhook/timestamps.go`,
`normalize_merge.go`). Instants are seconds.
-/
namespace Proofs.Webhook.Timestamps

def maxSkew : Int := 3600

def actionTime (parsed : Option Int) (received : Int) : Int :=
  match parsed with
  | none => received
  | some t => if t - received > maxSkew ∨ t - received < -maxSkew then received else t

/-- **HOOK-TIME-1.** An action is dated within an hour of its delivery, whatever the payload says. -/
theorem action_time_bounded (parsed received) :
    received - maxSkew ≤ actionTime parsed received ∧ actionTime parsed received ≤ received + maxSkew := by
  unfold actionTime maxSkew
  cases parsed with
  | none => dsimp only; omega
  | some t => dsimp only; split <;> omega

def mergedFast (created merged : Option Int) : Bool :=
  match created, merged with
  | some c, some m => 0 ≤ m - c && m - c ≤ 3600
  | _, _ => false

/-- **HOOK-TIME-2.** A fast merge was merged within an hour after it was opened, both times known. -/
theorem merged_fast_window (created merged) (h : mergedFast created merged = true) :
    ∃ c m, created = some c ∧ merged = some m ∧ c ≤ m ∧ m ≤ c + 3600 := by
  cases created <;> cases merged <;> simp [mergedFast] at h
  exact ⟨_, _, rfl, rfl, by omega, by omega⟩

end Proofs.Webhook.Timestamps
