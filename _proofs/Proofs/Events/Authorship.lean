/-!
# Authored commit counts

Models `countAuthored` and `pusherEmails` (`internal/eventsapi/authorship.go`).
-/
namespace Proofs.Events.Authorship

def authored (owned : String → Bool) (authors : List String) (normalize : String → String)
    (total : Nat) : Nat :=
  min (authors.countP fun a => owned (normalize a)) total

/-- **AUTH-1.** A push never credits more commits than it delivered, or than were inspected. -/
theorem authored_le (owned authors normalize total) :
    authored owned authors normalize total ≤ total ∧
    authored owned authors normalize total ≤ authors.length :=
  ⟨Nat.min_le_right _ _, Nat.le_trans (Nat.min_le_left _ _) List.countP_le_length⟩

/-- The owned set: normalized, without the empty address. -/
def ownedSet (emails : List String) (normalize : String → String) (a : String) : Bool :=
  a ∈ (emails.map normalize).filter (· ≠ "")

/-- **AUTH-2.** A commit without an author email is credited to nobody. -/
theorem empty_not_owned (emails normalize) : ownedSet emails normalize "" = false := by
  simp [ownedSet]

/-- **AUTH-3.** A pusher without emails is credited with no commit. -/
theorem no_emails_no_credit (authors normalize total) :
    authored (ownedSet [] normalize) authors normalize total = 0 := by
  simp [authored, ownedSet]

end Proofs.Events.Authorship
