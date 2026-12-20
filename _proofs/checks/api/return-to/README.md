# An accepted `return_to` stays on this origin

**Verdict: holds**, since `fix(api): refuse return_to paths that re-escape to another host`.

## Statement

**REDIR-1.** For every `raw`, when `oauthFlow.returnTo(raw)` accepts it:

- as a path (no scheme, no host), the result, as a browser reads it, starts with exactly one `/`, so it names no other host;
- as a URL, the URL's origin is one of `returnOrigins`.

A browser reads a URL with leading and trailing C0 controls and spaces stripped, tabs and newlines removed, and `\` read as `/`.

Code: `internal/api/oauth_return.go`.

## Proof

*Path.* `raw` holds none of `\`, CR, LF and tab, and does not start with `//`. `url.Parse` refuses other ASCII control characters. The result `s` is `parsed.String()`:

- `parsed` has no scheme and no host, and its path starts with `/`, as `raw` does.
- `String` writes that path, either as written in `raw` or re-escaped. Both forms escape `\`, controls and spaces, so a browser reads `s` unchanged.
- `s` starts with `/`. `pathOnThisApp` refuses an `s` that starts with `//`.

*URL.* `origin.Of(raw)` is in `returnOrigins`, and `String` writes back the scheme and host `url.Parse` read. ∎

Before the fix, `returnTo` returned `parsed.String()` without the `//` check. `String` re-escapes a path whose raw form is not a valid encoding, which decodes `%2F`, so `/%2fevil.example/x y` came back as `//evil.example/x%20y`.

## Machine check

`proof_test.go` runs `returnTo` on every string of up to 4 characters from `/ \ . : @ % 2 f a ? #`, space, tab, CR, LF and NUL. It also runs it on 200,000 random strings built from those characters and from pieces such as `https:`, `//`, `%2f` and `%5c`. It checks both cases of REDIR-1 on every accepted one.
