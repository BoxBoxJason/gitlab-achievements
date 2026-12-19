/-!
# Closed milestones

Models `latestEventOf` (`internal/webhook/lookup_milestones.go`). GitLab lists
the events newest first.
-/
namespace Proofs.Webhook.Milestones

structure Event where
  target : Nat
  author : Nat
  createdAt : Nat

def latestEventOf (events : List Event) (target : Nat) : Option Event :=
  events.find? (fun e => e.target == target)

/--
**HOOK-MILE-1.** The event credited is the milestone's own, and no event of
that milestone is more recent.
-/
theorem latest_event_spec (events : List Event) (target : Nat) (r : Event)
    (newestFirst : events.Pairwise fun a b => b.createdAt ≤ a.createdAt)
    (h : latestEventOf events target = some r) :
    r ∈ events ∧ r.target = target ∧
    ∀ e ∈ events, e.target = target → e.createdAt ≤ r.createdAt := by
  induction events with
  | nil => simp [latestEventOf] at h
  | cons x xs ih =>
    obtain ⟨hx, hxs⟩ := List.pairwise_cons.1 newestFirst
    by_cases t : x.target = target
    · have : x = r := by simpa [latestEventOf, t] using h
      subst this
      refine ⟨List.mem_cons_self, t, fun e he _ => ?_⟩
      rcases List.mem_cons.1 he with he | he
      · exact he ▸ Nat.le_refl _
      · exact hx e he
    · have h' : latestEventOf xs target = some r := by simpa [latestEventOf, t] using h
      obtain ⟨m, rt, le⟩ := ih hxs h'
      refine ⟨List.mem_cons_of_mem _ m, rt, fun e he et => ?_⟩
      rcases List.mem_cons.1 he with he | he
      · exact absurd (he ▸ et) t
      · exact le e he et

/-- **HOOK-MILE-2.** A milestone nobody is credited for has no close event in the listing. -/
theorem none_iff_absent (events : List Event) (target : Nat) :
    latestEventOf events target = none ↔ ∀ e ∈ events, e.target ≠ target := by
  simp [latestEventOf]

end Proofs.Webhook.Milestones
