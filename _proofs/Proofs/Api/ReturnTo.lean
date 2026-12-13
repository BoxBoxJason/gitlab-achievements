/-!
# Post-login redirects to a path

Models the relative branch of `oauthFlow.returnTo` (`internal/api/oauth_return.go`).
Assumes `url.URL.String` keeps the path's leading characters.
-/
namespace Proofs.Api.ReturnTo

/-- How a browser reads a URL: tabs and newlines dropped, `\` read as `/`. -/
def browser (s : List Char) : List Char :=
  (s.filter fun c => c ≠ '\t' ∧ c ≠ '\r' ∧ c ≠ '\n').map fun c => if c = '\\' then '/' else c

def accepted (s : List Char) : Prop :=
  '\\' ∉ s ∧ '\r' ∉ s ∧ '\n' ∉ s ∧ '\t' ∉ s ∧ s.head? = some '/' ∧ s.take 2 ≠ ['/', '/']

theorem browser_id (s : List Char) (h : ∀ c ∈ s, c ≠ '\\' ∧ c ≠ '\r' ∧ c ≠ '\n' ∧ c ≠ '\t') :
    browser s = s := by
  induction s with
  | nil => rfl
  | cons x xs ih =>
    have hx := h x (by simp)
    have := ih fun c hc => h c (List.mem_cons_of_mem _ hc)
    unfold browser at this ⊢
    rw [List.filter_cons_of_pos (by simp [hx]), List.map_cons, this, ite_eq_right hx.1]

/--
**REDIR-1.** An accepted path still starts with exactly one `/` as a browser
reads it, so it cannot name another host.
-/
theorem stays_on_origin (s : List Char) (h : accepted s) :
    (browser s).head? = some '/' ∧ (browser s).take 2 ≠ ['/', '/'] := by
  obtain ⟨a, b, c, d, head, two⟩ := h
  have : browser s = s := browser_id s fun x hx =>
    ⟨fun e => a (e ▸ hx), fun e => b (e ▸ hx), fun e => c (e ▸ hx), fun e => d (e ▸ hx)⟩
  rw [this]; exact ⟨head, two⟩

end Proofs.Api.ReturnTo
