package api

import (
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.uber.org/zap"
	"golang.org/x/oauth2"

	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
	"github.com/boxboxjason/gitlab-achievements/internal/origin"
)

const (
	// LoginPath starts the login flow.
	LoginPath = OAuthPathPrefix + "login"
	// CallbackPath is where GitLab returns the authorization code: the OAuth
	// application's redirect URI.
	CallbackPath = OAuthPathPrefix + "callback"
	// LogoutPath ends a session.
	LogoutPath = OAuthPathPrefix + "logout"

	// stateCookie carries the CSRF nonce across the redirect to GitLab.
	stateCookie = hostPrefix + "gitlab_achievements_oauth_state"
	// verifierCookie carries the PKCE verifier across the redirect.
	verifierCookie = hostPrefix + "gitlab_achievements_oauth_verifier"
	// returnCookie carries where to send the browser once it is logged in.
	returnCookie = hostPrefix + "gitlab_achievements_oauth_return"

	// returnToParam is the login query parameter naming where to land.
	returnToParam = "return_to"

	// flowTTL bounds how long a login may remain unfinished.
	flowTTL = 10 * time.Minute
	// stateBytes is the entropy in the CSRF nonce.
	stateBytes = 32
	// tokenEndpointTimeout bounds one call to GitLab's token endpoint.
	tokenEndpointTimeout = 10 * time.Second
	// maxRevokeResponse bounds how much of the revocation response is read.
	maxRevokeResponse = 4096
)

// OAuthOptions configures the login flow.
type OAuthOptions struct {
	// Landing returns where a login without return_to lands, given the
	// username. Nil lands on the user's record in this API.
	Landing func(username string) string
	// GitLabURL is the instance that authorizes logins.
	GitLabURL string
	// PublicURL is this app's externally reachable base URL. The redirect
	// URI is built from it.
	PublicURL string
	// ClientID identifies the OAuth application. ClientSecret is optional:
	// without one the app is a public client.
	ClientID     string
	ClientSecret string
	// ReturnOrigins are the origins besides PublicURL's that a browser may
	// be sent back to after logging in.
	ReturnOrigins []string
}

// oauthFlow implements the authorization-code flow with PKCE against
// GitLab.
type oauthFlow struct {
	config        *oauth2.Config
	sessions      *sessions
	verifier      Verifier
	httpClient    *http.Client
	returnOrigins map[string]bool
	landing       func(username string) string
	revokeURL     string
	secure        bool
}

// newOAuthFlow builds the flow. Cookies are marked Secure when PublicURL
// uses https.
func newOAuthFlow(opts *OAuthOptions, sessionStore *sessions, verifier Verifier) *oauthFlow {
	base := strings.TrimRight(opts.GitLabURL, "/")

	origins := map[string]bool{}

	for _, configured := range append([]string{opts.PublicURL}, opts.ReturnOrigins...) {
		if normalized, ok := origin.Of(configured); ok {
			origins[normalized] = true
		}
	}

	return &oauthFlow{
		config: &oauth2.Config{
			ClientID:     opts.ClientID,
			ClientSecret: opts.ClientSecret,
			Endpoint: oauth2.Endpoint{
				AuthURL:  base + "/oauth/authorize",
				TokenURL: base + "/oauth/token",
			},
			RedirectURL: strings.TrimRight(opts.PublicURL, "/") + CallbackPath,
			Scopes:      []string{"read_user"},
		},
		sessions: sessionStore,
		verifier: verifier,
		httpClient: &http.Client{
			Timeout:   tokenEndpointTimeout,
			Transport: metrics.Transport("oauth", http.DefaultTransport),
		},
		returnOrigins: origins,
		landing:       opts.Landing,
		revokeURL:     base + "/oauth/revoke",
		secure:        strings.HasPrefix(strings.ToLower(opts.PublicURL), "https://"),
	}
}

// routes registers the login flow routes.
func (f *oauthFlow) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+LoginPath, f.handleLogin)
	mux.HandleFunc("GET "+CallbackPath, f.handleCallback)
	mux.HandleFunc("POST "+LogoutPath, f.handleLogout)
}

// handleLogin redirects the browser to GitLab's authorization page, after
// setting the CSRF nonce, PKCE verifier and return_to cookies. A refused
// return_to answers 400.
func (f *oauthFlow) handleLogin(resp http.ResponseWriter, req *http.Request) {
	returnTo, err := f.returnTo(req.URL.Query().Get(returnToParam))
	if err != nil {
		writeError(resp, http.StatusBadRequest, err.Error())

		return
	}

	state, err := randomToken()
	if err != nil {
		zap.L().Error("failed to start an oauth login", zap.Error(err))
		writeError(resp, http.StatusInternalServerError, "internal error")

		return
	}

	verifier := oauth2.GenerateVerifier()

	f.setFlowCookie(resp, stateCookie, state)
	f.setFlowCookie(resp, verifierCookie, verifier)

	if returnTo != "" {
		f.setFlowCookie(resp, returnCookie, base64.RawURLEncoding.EncodeToString([]byte(returnTo)))
	} else {
		// Clear a destination left by an earlier, abandoned login.
		f.clearFlowCookie(resp, returnCookie)
	}

	http.Redirect(resp, req,
		f.config.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)),
		http.StatusFound)
}

// handleCallback validates the callback, exchanges the authorization code
// for a token and opens a session.
func (f *oauthFlow) handleCallback(resp http.ResponseWriter, req *http.Request) {
	// GitLab reports a refusal in the query string.
	if gitlabErr := req.URL.Query().Get("error"); gitlabErr != "" {
		f.clearFlowCookies(resp)
		zap.L().Info("gitlab refused an oauth login", zap.String("error", gitlabErr))
		writeError(resp, http.StatusUnauthorized, "gitlab refused the login")

		return
	}

	code, err := f.validateCallback(req)
	if err != nil {
		f.clearFlowCookies(resp)
		zap.L().Warn("rejected an oauth callback", zap.Error(err))
		writeError(resp, http.StatusBadRequest, "invalid login callback")

		return
	}

	verifier, err := req.Cookie(f.cookieName(verifierCookie))
	if err != nil {
		f.clearFlowCookies(resp)
		writeError(resp, http.StatusBadRequest, "login expired, start again")

		return
	}

	token, err := f.config.Exchange(f.tokenContext(req.Context()), code, oauth2.VerifierOption(verifier.Value))
	if err != nil {
		f.clearFlowCookies(resp)
		zap.L().Warn("failed to exchange an oauth authorization code", zap.Error(err))
		writeError(resp, http.StatusBadGateway, "could not complete the login with gitlab")

		return
	}

	f.establish(resp, req, token)
}

// validateCallback checks the callback carries a code and a state matching
// the state cookie, compared in constant time.
func (f *oauthFlow) validateCallback(req *http.Request) (string, error) {
	state, err := req.Cookie(f.cookieName(stateCookie))
	if err != nil {
		return "", errors.New("no login in progress for this browser")
	}

	returned := req.URL.Query().Get("state")
	if subtle.ConstantTimeCompare([]byte(returned), []byte(state.Value)) != 1 {
		return "", errors.New("state did not match the one this login started with")
	}

	code := req.URL.Query().Get("code")
	if code == "" {
		return "", errors.New("callback carried no authorization code")
	}

	return code, nil
}

// establish verifies a newly issued token, opens a session on it, sets
// the session cookie and redirects to the return_to, the landing page, or
// the user's record.
func (f *oauthFlow) establish(resp http.ResponseWriter, req *http.Request, token *oauth2.Token) {
	identity, err := f.verifier.Verify(req.Context(), token.AccessToken)
	if errors.Is(err, ErrForbidden) {
		f.clearFlowCookies(resp)
		zap.L().Info("refused a login from outside the allowed group", zap.Error(err))
		writeError(resp, http.StatusForbidden, "this GitLab account is not allowed to use this app")

		return
	}

	if err != nil {
		f.clearFlowCookies(resp)
		zap.L().Warn("gitlab issued a token it would not then honor", zap.Error(err))
		writeError(resp, http.StatusBadGateway, "could not complete the login with gitlab")

		return
	}

	sessionID, expiresAt, err := f.sessions.create(req.Context(), tokensOf(token))
	if err != nil {
		f.clearFlowCookies(resp)
		zap.L().Error("failed to open a session", zap.Error(err))
		writeError(resp, http.StatusInternalServerError, "internal error")

		return
	}

	landing := PathPrefix + "users/" + url.PathEscape(identity.Username)
	if f.landing != nil {
		landing = f.landing(identity.Username)
	}

	if returnTo := f.stashedReturnTo(req); returnTo != "" {
		landing = returnTo
	}

	f.endPreviousSession(req)
	f.clearFlowCookies(resp)
	http.SetCookie(resp, f.cookie(SessionCookie, sessionID, int(time.Until(expiresAt).Seconds())))

	// landing is a path on this app or a URL on an allowed origin.
	http.Redirect(resp, req, landing, http.StatusFound) //nolint:gosec // see above
}

// endPreviousSession ends the session a browser logging in again still
// holds.
func (f *oauthFlow) endPreviousSession(req *http.Request) {
	previous, err := req.Cookie(f.cookieName(SessionCookie))
	if err != nil {
		return
	}

	err = f.endSession(req.Context(), previous.Value)
	if err != nil {
		zap.L().Warn("failed to delete the session a new login replaced", zap.Error(err))
	}
}
