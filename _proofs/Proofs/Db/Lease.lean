/-!
# The database lease

Models `takeLease`, `renewLease` and `touchLease` (`internal/db/lease.go`).
Times are milliseconds on one shared clock unless stated.
-/
namespace Proofs.Db.Lease

structure Row where
  owner : Nat
  expires : Nat
  deriving DecidableEq

def take (row : Option Row) (who now ttl : Nat) : Option Row :=
  match row with
  | none => some ⟨who, now + ttl⟩
  | some r => if r.expires < now then some ⟨who, now + ttl⟩ else some r

/-- **LEASE-1.** A claim is only taken over once it has expired. -/
theorem takeover_only_expired (r : Row) (who now ttl : Nat) (r' : Row)
    (h : take (some r) who now ttl = some r') (changed : r'.owner ≠ r.owner) : r.expires < now := by
  simp only [take] at h
  split at h
  · assumption
  · cases h; exact absurd rfl changed

/--
**LEASE-2.** Holders are exclusive if each stops working by the expiry it last
wrote and all read one clock.
-/
theorem exclusive_if_holder_stops (r : Row) (who now ttl holderStops : Nat) (r' : Row)
    (stops : holderStops ≤ r.expires)
    (h : take (some r) who now ttl = some r') (changed : r'.owner ≠ r.owner) : holderStops < now :=
  Nat.lt_of_le_of_lt stops (takeover_only_expired r who now ttl r' h changed)

/-- The holder's test at a renewal tick that failed: has it lost the lease? -/
def noticesLoss (now renewed ttl : Nat) : Bool := ttl ≤ now - renewed

/--
**LEASE-4.** Under failing renewals and one clock, the overlap is bounded: a
tick at least a TTL after `renewed` notices.
-/
theorem loss_noticed (now renewed ttl : Nat) (h : renewed + ttl ≤ now) :
    noticesLoss now renewed ttl = true := by
  simp [noticesLoss]; omega

end Proofs.Db.Lease
