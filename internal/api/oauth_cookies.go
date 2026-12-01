package api

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"strings"
)

// setFlowCookie stores one short-lived value for the duration of a login.
func (f *oauthFlow) setFlowCookie(resp http.ResponseWriter, name, value string) {
	cookie := f.cookie(name, value, int(flowTTL.Seconds())) //nolint:gosec // attributes are set by f.cookie
	cookie.Path = f.flowCookiePath()

	http.SetCookie(resp, cookie)
}

// clearFlowCookies deletes the login's temporary cookies.
func (f *oauthFlow) clearFlowCookies(resp http.ResponseWriter) {
	for _, name := range []string{stateCookie, verifierCookie, returnCookie} {
		f.clearFlowCookie(resp, name)
	}
}

// clearFlowCookie drops one of the login's temporary cookies.
func (f *oauthFlow) clearFlowCookie(resp http.ResponseWriter, name string) {
	cookie := f.cookie(name, "", -1) //nolint:gosec // attributes are set by f.cookie
	cookie.Path = f.flowCookiePath()

	http.SetCookie(resp, cookie)
}

// flowCookiePath is the Path of the login cookies: the OAuth routes, or /
// for __Host- prefixed cookies.
func (f *oauthFlow) flowCookiePath() string {
	if f.secure {
		return "/"
	}

	return OAuthPathPrefix
}

// cookieName returns the cookie's name on this deployment: without the
// __Host- prefix when PublicURL is plain http.
func (f *oauthFlow) cookieName(name string) string {
	if f.secure {
		return name
	}

	return strings.TrimPrefix(name, hostPrefix)
}

// cookie builds an HttpOnly, SameSite=Lax cookie, Secure when PublicURL
// uses https.
func (f *oauthFlow) cookie(name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // HttpOnly/Secure/SameSite are all set below
		Name:     f.cookieName(name),
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   f.secure,
		SameSite: http.SameSiteLaxMode,
	}
}

// randomToken returns a URL-safe random value for use as a CSRF nonce.
func randomToken() (string, error) {
	raw := make([]byte, stateBytes)

	_, err := rand.Read(raw)
	if err != nil {
		return "", err //nolint:wrapcheck // wrapped by the caller with the operation that needed it
	}

	return base64.RawURLEncoding.EncodeToString(raw), nil
}
