/-!
# Which day an activity counts on

`Engine.Process` moves `occurredAt` into the configured zone before
`recordActivityDay` reads its date and hour (`internal/engine`). Instants and
offsets are in seconds; `zone` gives the configured zone's offset at an instant.
-/
namespace Proofs.Engine.Day

def date (instant offset : Int) : Int := (instant + offset) / 86400
def hour (instant offset : Int) : Int := (instant + offset) % 86400 / 3600

/-- A timestamp as a producer reports it. -/
structure Stamp where
  instant : Int
  offset : Int

def recorded (zone : Int → Int) (t : Stamp) : Int × Int :=
  (date t.instant (zone t.instant), hour t.instant (zone t.instant))

/-- **ENG-TZ-1.** Equal instants carried in equal offsets give the same day and hour. -/
theorem same_offset (i o₁ o₂ : Int) (h : o₁ = o₂) : date i o₁ = date i o₂ ∧ hour i o₁ = hour i o₂ := by
  subst h; exact ⟨rfl, rfl⟩

/-- **ENG-TZ-2.** The day and hour depend only on the instant, not on the producer's offset. -/
theorem independent_of_producer (zone : Int → Int) (a b : Stamp) (h : a.instant = b.instant) :
    recorded zone a = recorded zone b := by
  simp [recorded, h]

end Proofs.Engine.Day
