package api

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/boxboxjason/gitlab-achievements/internal/origin"
)

// errReturnTo reports a return_to the login flow refuses.
var errReturnTo = errors.New("return_to must be a path on this app or a URL on an allowed origin")

// stashedReturnTo reads back and re-validates the stashed return_to.
func (f *oauthFlow) stashedReturnTo(req *http.Request) string {
	cookie, err := req.Cookie(f.cookieName(returnCookie))
	if err != nil {
		return ""
	}

	raw, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		return ""
	}

	returnTo, err := f.returnTo(string(raw))
	if err != nil {
		return ""
	}

	return returnTo
}

// returnTo validates where a browser may be sent after logging in: a path
// on this app, or a URL on an allowed origin. Protocol-relative and
// backslash forms are refused. It returns "" for an empty raw.
//
// Proof: REDIR-1 in _proofs/checks/api/return-to/README.md.
func (f *oauthFlow) returnTo(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}

	if strings.ContainsAny(raw, "\\\r\n\t") || strings.HasPrefix(raw, "//") {
		return "", errReturnTo
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return "", errReturnTo
	}

	if parsed.Scheme == "" && parsed.Host == "" && strings.HasPrefix(raw, "/") {
		return pathOnThisApp(parsed)
	}

	target, ok := origin.Of(raw)
	if !ok || !f.returnOrigins[target] {
		return "", errReturnTo
	}

	return parsed.String(), nil
}

// pathOnThisApp returns the path parsed as String writes it back, refusing
// it when that starts with "//", which a browser reads as another host.
func pathOnThisApp(parsed *url.URL) (string, error) {
	path := parsed.String()
	if strings.HasPrefix(path, "//") {
		return "", errReturnTo
	}

	return path, nil
}
