//proof:target internal/api

package api

import (
	"math/rand/v2"
	"net/url"
	"strings"
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/origin"
)

// returnToAlphabet holds the characters that change how a URL is read.
var returnToAlphabet = []string{"/", "\\", ".", ":", "@", "%", "2", "f", "a", "?", "#", " ", "\t", "\n", "\r", "\x00"}

// returnToTokens are longer pieces random candidates are also built from.
var returnToTokens = []string{"https:", "http:", "//", "app.example", "evil.example", "%2f", "%5c", "javascript:", "/.", ".."}

// returnToBrowser reads s as a browser's URL parser does: leading and
// trailing C0 controls and spaces stripped, tabs and newlines removed, and
// backslashes taken as slashes.
func returnToBrowser(s string) string {
	s = strings.TrimFunc(s, func(r rune) bool { return r <= ' ' })
	s = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(s)

	return strings.ReplaceAll(s, "\\", "/")
}

// returnToCheck fails when an accepted raw leaves the allowed origins.
func returnToCheck(t *testing.T, flow *oauthFlow, raw string) {
	t.Helper()

	accepted, err := flow.returnTo(raw)
	if err != nil || accepted == "" {
		return
	}

	parsed, err := url.Parse(accepted)
	if err != nil {
		t.Fatalf("%q was accepted as %q, which does not parse: %v", raw, accepted, err)
	}

	if parsed.Scheme != "" || parsed.Host != "" {
		if target, ok := origin.Of(accepted); !ok || !flow.returnOrigins[target] {
			t.Fatalf("%q was accepted as %q, on origin %q", raw, accepted, target)
		}

		return
	}

	read := returnToBrowser(accepted)
	if !strings.HasPrefix(read, "/") || strings.HasPrefix(read, "//") {
		t.Fatalf("%q was accepted as %q, which a browser reads as %q", raw, accepted, read)
	}
}

// TestProofReturnTo checks REDIR-1 on every string of up to 4 characters
// that matter to URL parsing, and on random longer ones: an accepted path is
// read by a browser as a path on this origin, and an accepted URL is on an
// allowed origin.
func TestProofReturnTo(t *testing.T) {
	t.Parallel()

	flow := &oauthFlow{returnOrigins: map[string]bool{"https://app.example": true}}

	var enumerate func(prefix string, length int)

	enumerate = func(prefix string, length int) {
		returnToCheck(t, flow, prefix)

		if length == 0 {
			return
		}

		for _, next := range returnToAlphabet {
			enumerate(prefix+next, length-1)
		}
	}

	enumerate("", 4)

	random := rand.New(rand.NewPCG(47, 48))

	for range 200_000 {
		var raw strings.Builder

		for range 1 + random.IntN(10) {
			if random.IntN(3) == 0 {
				raw.WriteString(returnToTokens[random.IntN(len(returnToTokens))])
			} else {
				raw.WriteString(returnToAlphabet[random.IntN(len(returnToAlphabet))])
			}
		}

		returnToCheck(t, flow, raw.String())
	}
}
