/-!
# The database lease

Models `takeLease`, `renewLease` and `touchLease` (`internal/db/lease.go`).
Times are milliseconds on one shared clock.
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

/-- When the holder's expiry timer fires: a TTL after its last successful attempt began. -/
def deadline (attempt ttl : Nat) : Nat := attempt + ttl

/--
**LEASE-3.** Nobody takes a lease over before its holder has stopped: the row's
expiry was computed at `written`, after the attempt began.
-/
theorem holders_exclusive (holder who attempt written now ttl : Nat) (r' : Row)
    (later : attempt ≤ written)
    (h : take (some ⟨holder, written + ttl⟩) who now ttl = some r') (changed : r'.owner ≠ holder) :
    deadline attempt ttl < now :=
  exclusive_if_holder_stops ⟨holder, written + ttl⟩ who now ttl _ r'
    (by simp [deadline]; omega) h changed

/-- How one attempt to create the row ends, as `(taken, failed)`. -/
def insert (inserted rowExists : Bool) : Bool × Bool :=
  if inserted then (true, false) else (false, !rowExists)

/--
**LEASE-5.** A failed insert reads as "held by someone else" only when a row is
there to hold it, and is reported otherwise.
-/
theorem failure_reported (rowExists : Bool) : insert false rowExists = (false, !rowExists) := rfl

end Proofs.Db.Lease
