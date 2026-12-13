/-!
# Which day an activity counts on

`recordActivityDay` formats `occurredAt` in the timestamp's own offset
(`internal/engine/days.go`). Instants and offsets are in seconds.
-/
namespace Proofs.Engine.Day

def date (instant offset : Int) : Int := (instant + offset) / 86400
def hour (instant offset : Int) : Int := (instant + offset) % 86400 / 3600

/-- **ENG-TZ-1.** Equal instants carried in equal offsets give the same day and hour. -/
theorem same_offset (i o₁ o₂ : Int) (h : o₁ = o₂) : date i o₁ = date i o₂ ∧ hour i o₁ = hour i o₂ := by
  subst h; exact ⟨rfl, rfl⟩

end Proofs.Engine.Day
