/-!
# Listing a new ref's newest commits

Models `newestEmails` (`internal/eventsapi/graph_range.go`). The frontier is a
list of commit dates and ids.
-/
namespace Proofs.Events.NewestCommits

/-- `x` is a pick a max-priority queue may make. -/
def Top (queue : List (Nat × Nat)) (x : Nat × Nat) : Prop :=
  x ∈ queue ∧ ∀ y ∈ queue, y.1 ≤ x.1

/-- The check `newestEmails` makes: no other queued commit shares the date. -/
def Untied (queue : List (Nat × Nat)) (x : Nat × Nat) : Prop :=
  ∀ y ∈ queue, y.1 = x.1 → y = x

/--
**NEWEST-1.** Whenever the walk answers, each commit it listed was the only
one a by-date listing could list next, whatever order the heap breaks ties in.
-/
theorem pick_forced (queue x y) (hx : Top queue x) (tie : Untied queue x) (hy : Top queue y) :
    y = x :=
  tie y hy.1 (Nat.le_antisymm (hx.2 y hy.1) (hy.2 x hx.1))

end Proofs.Events.NewestCommits
