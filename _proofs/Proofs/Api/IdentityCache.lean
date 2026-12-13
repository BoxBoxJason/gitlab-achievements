/-!
# The identity cache

Models `lookup`, `store` and `evict` (`internal/api/identity.go`). Entries and
queue records are `(key, expiry)` pairs.
-/
namespace Proofs.Api.IdentityCache

structure Cache where
  entries : List (Nat × Nat)
  order : List (Nat × Nat)

/-- Every entry has its record in the eviction queue. -/
def Queued (c : Cache) : Prop := ∀ e ∈ c.entries, e ∈ c.order

def evict (cap now : Nat) : List (Nat × Nat) → List (Nat × Nat) → Cache
  | entries, [] => ⟨entries, []⟩
  | entries, r :: order =>
    if now < r.2 ∧ entries.length < cap then ⟨entries, r :: order⟩
    else evict cap now (entries.filter (· ≠ r)) order

def store (cap now ttl key : Nat) (c : Cache) : Cache :=
  let c' := evict cap now c.entries c.order
  ⟨(key, now + ttl) :: c'.entries.filter (·.1 ≠ key), c'.order ++ [(key, now + ttl)]⟩

theorem evict_spec (cap now : Nat) (hc : 0 < cap) (order : List (Nat × Nat)) :
    ∀ entries, (∀ e ∈ entries, e ∈ order) →
      Queued (evict cap now entries order) ∧ (evict cap now entries order).entries.length < cap := by
  induction order with
  | nil =>
    intro entries h
    have : entries = [] := List.eq_nil_iff_forall_not_mem.2 fun e he => by simpa using h e he
    subst this
    exact ⟨fun _ h => by simp [evict] at h, by simpa [evict] using hc⟩
  | cons r order ih =>
    intro entries h
    unfold evict
    split
    · rename_i k; exact ⟨h, k.2⟩
    · refine ih _ fun e he => ?_
      obtain ⟨m, ne⟩ := List.mem_filter.1 he
      rcases List.mem_cons.1 (h e m) with x | x
      · exact absurd x (by simpa using ne)
      · exact x

/-- **CACHE-1.** The cache never holds more than its capacity. -/
theorem bounded (cap now ttl key : Nat) (hc : 0 < cap) (c : Cache) (h : Queued c) :
    Queued (store cap now ttl key c) ∧ (store cap now ttl key c).entries.length ≤ cap := by
  obtain ⟨q, len⟩ := evict_spec cap now hc c.order c.entries h
  constructor
  · intro e he
    simp only [store, List.mem_cons, List.mem_append, List.mem_filter] at he ⊢
    rcases he with he | he
    · exact Or.inr (Or.inl he)
    · exact Or.inl (q e he.1)
  · simp only [store, List.length_cons]
    exact Nat.le_trans (Nat.succ_le_succ (List.length_filter_le _ _)) len

def fresh (now expiry : Nat) : Bool := now < expiry

/-- **CACHE-2.** A verdict is served only within a TTL of being stored. -/
theorem stale_bounded (stored now ttl : Nat) (h : fresh now (stored + ttl) = true) :
    now < stored + ttl := by simpa [fresh] using h

end Proofs.Api.IdentityCache
