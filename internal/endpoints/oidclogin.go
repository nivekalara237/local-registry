package endpoints

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/auth/oidc"
	"github.com/nivekalara237/local-registry/internal/auth/provider"
	"github.com/nivekalara237/local-registry/internal/core"
)

const (
	// OIDCPathPrefix starts the routes of the OIDC logins (auth.type oidc).
	OIDCPathPrefix = "/auth/oidc/"
	// oidcSelfLoginPattern is the self-login route: the login form of the web interface sends
	// a user name and a password, checked at the issuer {name}.
	oidcSelfLoginPattern = "POST " + OIDCPathPrefix + "{name}/login"
	// oidcRedirectPattern starts a redirect login: the browser goes to the login page of the
	// issuer {name}.
	oidcRedirectPattern = "GET " + OIDCPathPrefix + "{name}/login"
	// oidcCallbackPattern ends a redirect login: the issuer sends the browser back there.
	oidcCallbackPattern = "GET " + OIDCPathPrefix + "{name}/callback"
	// OIDCStateCookieName is the cookie that binds a redirect login to the browser that started
	// it (login CSRF): it holds the state, for PendingTTL. SameSite=Lax, so that the browser sends
	// it back on the redirect from the issuer, a navigation from another site.
	OIDCStateCookieName = "__Host-lr_oidc"
	// LoginErrorParameter is the query parameter that tells the web interface why a redirect
	// login was refused: denied, expired or failed.
	LoginErrorParameter = "login_error"
	// selfLoginRequestLimit bounds the JSON body of a self-login.
	selfLoginRequestLimit = 4 << 10
)

// selfLoginRequest is the body of POST /auth/oidc/{name}/login.
type selfLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// IsOIDCLoginPath reports whether path is a login route of an OIDC issuer, such as
// /auth/oidc/keycloak/login: it answers without credentials, even with --anonymous-read=false,
// and only the allowed origins may call it from a browser.
func IsOIDCLoginPath(path string) bool {
	rest, found := strings.CutPrefix(path, OIDCPathPrefix)
	if !found {
		return false
	}
	name, action, found := strings.Cut(rest, "/")
	return found && name != "" && action == "login"
}

// isOIDCRoute reports whether path is a route of an OIDC login: its login route, its callback,
// its logout route or the callback of the logout. They answer without credentials, even with
// --anonymous-read=false: the logout checks the session itself.
func isOIDCRoute(path string) bool {
	if IsOIDCLoginPath(path) || IsOIDCLogoutPath(path) {
		return true
	}
	rest, found := strings.CutPrefix(path, OIDCPathPrefix)
	if !found {
		return false
	}
	name, action, found := strings.Cut(rest, "/")
	return found && name != "" && (action == "callback" || action == "logout/callback")
}

// newOIDCService returns the OIDC logins of cfg, nil when there are none: auth.type oidc, with
// login sessions and at least one issuer with a login block. chain holds the authenticator of
// the JWTs, which verifies the ID tokens.
func newOIDCService(cfg UploadConfig, chain auth.Chain, sessions *loginSessions) *oidc.Service {
	if cfg.Auth == nil || cfg.Auth.Type.Canonical() != auth.AuthMethodOIDC || sessions == nil || !cfg.Auth.OAuth2.HasLogin() {
		return nil
	}
	verifier := provider.OAuth2Of(chain)
	if verifier == nil {
		return nil
	}
	service, err := oidc.New(cfg.Auth.OAuth2, cfg.PublicURL, verifier)
	if err != nil {
		// The command line validates the configuration first; fail closed: no OIDC login.
		slog.Error("oidc login disabled", "error", err)
		return nil
	}
	return service
}

// addOIDCRoutes registers the OIDC logins, and the purge of the redirect logins in progress
// while the server serves. Without them, nothing: the routes answer 404.
//
//	POST /auth/oidc/{name}/login                   {"username","password"} → 200, Set-Cookie, the caller (as /whoami)
//	GET  /auth/oidc/{name}/login[?return_to=/path]  → 302 to the login page of the issuer
//	GET  /auth/oidc/{name}/callback?code&state      → 303 to the web interface, logged in or with login_error
//	POST /auth/oidc/{name}/logout                   form csrf_token, return_to → logout at the issuer (oidclogout.go)
//	GET  /auth/oidc/{name}/logout/callback?state    → 303 to the web interface, with logout=done
func (s *uploader) addOIDCRoutes() {
	if s.oidc == nil {
		return
	}
	s.reg.Background = append(s.reg.Background, s.oidc.Run)
	s.reg.Mux.HandleFunc(oidcSelfLoginPattern, s.oidcSelfLogin)
	s.reg.Mux.HandleFunc(oidcRedirectPattern, s.oidcRedirectLogin)
	s.reg.Mux.HandleFunc(oidcCallbackPattern, s.oidcCallback)
	s.reg.Mux.HandleFunc(oidcLogoutPattern, s.oidcLogout)
	s.reg.Mux.HandleFunc(oidcLogoutCallbackPattern, s.oidcLogoutCallback)
}

// oidcRedirectLogin starts a redirect login with the issuer {name}: it keeps a new login for
// oidc.PendingTTL, binds its state to the browser with the cookie OIDCStateCookieName, and
// sends the browser to the login page of the issuer. return_to is the path of the web interface
// to come back to (its root by default).
func (s *uploader) oidcRedirectLogin(w http.ResponseWriter, r *http.Request) {
	issuerName := r.PathValue("name")
	setLoginHeaders(w)
	if !isSecureRequest(r) && !isLoopbackHost(r.Host) {
		core.WriteError(w, r, core.Errorf(http.StatusBadRequest, "sessions need https"))
		return
	}
	authorizationURL, state, err := s.oidc.BeginRedirect(r.Context(), issuerName, r.URL.Query().Get("return_to"))
	switch {
	case errors.Is(err, oidc.ErrNoLogin):
		core.WriteError(w, r, core.Errorf(http.StatusNotFound, "no redirect login for issuer %q", issuerName))
		return
	case errors.Is(err, oidc.ErrInvalidReturnTo):
		core.WriteError(w, r, core.Errorf(http.StatusBadRequest, "%v", err))
		return
	case errors.Is(err, oidc.ErrBusy):
		w.Header().Set("Retry-After", "60")
		core.WriteError(w, r, core.Errorf(http.StatusServiceUnavailable, "%v", err))
		return
	case err != nil:
		slog.Warn("oidc redirect login: identity provider unavailable", "issuer", issuerName, "error", err)
		core.WriteError(w, r, core.Errorf(http.StatusBadGateway, "identity provider unavailable: retry later"))
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: OIDCStateCookieName, Value: state, Path: "/", MaxAge: int(oidc.PendingTTL.Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	debugOIDC(r, "redirect login started", issuerName, "authorization_endpoint", withoutQuery(authorizationURL),
		"redirect_uri", queryValue(authorizationURL, "redirect_uri"), "scope", queryValue(authorizationURL, "scope"),
		"return_to", r.URL.Query().Get("return_to"))
	http.Redirect(w, r, authorizationURL, http.StatusFound)
}

// oidcCallback ends a redirect login: the state must be the one of the cookie of the browser,
// and the login it names must be in progress for this issuer. It trades the code for an ID
// token, opens a session for the person it names, and sends the browser back to the web
// interface, at the return_to of the login. A refused login also goes back there, with
// login_error (denied, expired or failed); the audit log says why.
func (s *uploader) oidcCallback(w http.ResponseWriter, r *http.Request) {
	issuerName := r.PathValue("name")
	setLoginHeaders(w)
	// The cookie serves once, whatever happens.
	http.SetCookie(w, &http.Cookie{
		Name: OIDCStateCookieName, Value: "", Path: "/", MaxAge: -1,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	auditFields := map[string]any{"method": string(auth.AuthMethodOIDC), "issuer": issuerName}
	refuse := func(returnTo, loginError, reason string) {
		debugOIDC(r, "redirect login refused", issuerName, "reason", reason, LoginErrorParameter, loginError)
		fields := map[string]any{"method": string(auth.AuthMethodOIDC), "issuer": issuerName, LoginErrorParameter: loginError}
		s.recordLoginFailureWith(r, http.StatusSeeOther, "redirect login refused", reason, fields)
		http.Redirect(w, r, s.uiAddress(returnTo, loginError), http.StatusSeeOther)
	}
	if !isSecureRequest(r) && !isLoopbackHost(r.Host) {
		refuse("/", oidc.LoginFailed, "sessions need https")
		return
	}

	query := r.URL.Query()
	callback := oidc.Callback{State: query.Get("state"), Code: query.Get("code"), Error: query.Get("error"), Issuer: query.Get("iss")}
	debugOIDC(r, "callback received", issuerName, "code_sent", callback.Code != "", "state_sent", callback.State != "",
		"error", callback.Error, "error_description", query.Get("error_description"), "iss", callback.Issuer)
	cookie, err := r.Cookie(OIDCStateCookieName)
	switch {
	case callback.State == "":
		refuse("/", oidc.LoginFailed, "no state")
		return
	case err != nil:
		// The cookie lives as long as the login: without it, the login is too old, or was
		// started in another browser.
		refuse(s.oidc.CancelRedirect(callback.State), oidc.LoginExpired, "no state cookie")
		return
	case subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(callback.State)) != 1:
		// Login CSRF: a link of another site, with its own state, followed by this browser.
		s.oidc.CancelRedirect(callback.State)
		refuse("/", oidc.LoginFailed, "state cookie mismatch")
		return
	}

	identity, returnTo, err := s.oidc.FinishRedirect(r.Context(), issuerName, callback)
	switch {
	case errors.Is(err, oidc.ErrNoLogin):
		core.WriteError(w, r, core.Errorf(http.StatusNotFound, "no redirect login for issuer %q", issuerName))
		return
	case errors.Is(err, oidc.ErrUnavailable):
		slog.Warn("oidc redirect login: identity provider unavailable", "issuer", issuerName, "error", err)
		refuse(returnTo, oidc.LoginFailed, err.Error())
		return
	case err != nil:
		reason := auth.RefusalReason(err)
		if reason == "" {
			reason = "id token refused"
		}
		refuse(returnTo, oidc.LoginErrorOf(err), reason)
		return
	}
	debugOIDC(r, "redirect login done", issuerName, "subject", identity.Principal.Subject, "permissions", identity.Principal.Permissions)
	if s.startLoginSession(w, r, identity.Principal, identity.IDToken, auditFields) != nil {
		http.Redirect(w, r, s.uiAddress(returnTo, ""), http.StatusSeeOther)
	}
}

// uiAddress is the address of the web interface at returnTo (a path checked by
// oidc.CleanReturnTo; "" for its root), with login_error in its query when not empty.
func (s *uploader) uiAddress(returnTo, loginError string) string {
	return s.uiAddressWith(returnTo, LoginErrorParameter, loginError)
}

// uiAddressWith is the address of the web interface at returnTo (a path checked by
// oidc.CleanReturnTo; "" for its root), with parameter=value in its query when value is not
// empty, such as login_error=expired or logout=done.
func (s *uploader) uiAddressWith(returnTo, parameter, value string) string {
	if returnTo == "" {
		returnTo = "/"
	}
	address, err := url.Parse(strings.TrimSuffix(s.cfg.UIURL, "/") + returnTo)
	if err != nil {
		address = &url.URL{Path: "/"}
	}
	if value != "" {
		query := address.Query()
		query.Set(parameter, value)
		address.RawQuery = query.Encode()
	}
	return address.String()
}

// setLoginHeaders keeps the answers of the login routes out of the caches, and their address,
// which holds a code or a state, out of the Referer of the next page.
func setLoginHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

// oidcSelfLogin checks the user name and the password of the body at the issuer {name}
// (password grant), and opens a session for the person its ID token names, as POST
// /auth/session does: same https rule, same limit of failed logins, same answer. The answer
// to a refused login is the same whatever the cause, the audit log says why.
func (s *uploader) oidcSelfLogin(w http.ResponseWriter, r *http.Request) {
	issuerName := r.PathValue("name")
	setLoginHeaders(w)
	auditFields := func(username string) map[string]any {
		fields := map[string]any{"method": string(auth.AuthMethodOIDC), "issuer": issuerName}
		if username != "" {
			fields["username"] = username
		}
		return fields
	}
	refuse := func(status int, message, reason, username string) {
		debugOIDC(r, "self-login refused", issuerName, "username", username, "status", status, "reason", reason)
		s.recordLoginFailureWith(r, status, message, reason, auditFields(username))
		core.WriteError(w, r, core.Errorf(status, "%s", message))
	}

	if !isSecureRequest(r) && !isLoopbackHost(r.Host) {
		refuse(http.StatusBadRequest, "sessions need https", "", "")
		return
	}
	if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != "application/json" {
		refuse(http.StatusUnsupportedMediaType, "send the user name and the password as JSON (Content-Type: application/json)", "", "")
		return
	}
	var body selfLoginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, selfLoginRequestLimit)).Decode(&body); err != nil {
		refuse(http.StatusBadRequest, "invalid JSON body: want {\"username\": …, \"password\": …}", "", "")
		return
	}

	sessions := s.loginSessions
	limiterKey := oidcLimiterKey(r, issuerName, body.Username)
	if wait := sessions.limiter.Wait(limiterKey); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		refuse(http.StatusTooManyRequests, "too many failed logins: retry later", "", body.Username)
		return
	}
	debugOIDC(r, "self-login attempt", issuerName, "username", body.Username)
	identity, err := s.oidc.SelfLogin(r.Context(), issuerName, body.Username, body.Password)
	switch {
	case errors.Is(err, oidc.ErrNoLogin):
		refuse(http.StatusNotFound, "no self-login for issuer "+strconv.Quote(issuerName), "", "")
		return
	case errors.Is(err, oidc.ErrUnavailable):
		// The person is not at fault: no failure counted. The cause goes to the audit log only.
		slog.Warn("oidc self-login: identity provider unavailable", "issuer", issuerName, "error", err)
		refuse(http.StatusBadGateway, "identity provider unavailable: retry later", err.Error(), body.Username)
		return
	case err != nil:
		sessions.limiter.Fail(limiterKey)
		reason := auth.RefusalReason(err)
		if reason == "" {
			reason = "id token refused"
		}
		refuse(http.StatusUnauthorized, "invalid user name or password", reason, body.Username)
		return
	}
	sessions.limiter.Succeed(limiterKey)
	debugOIDC(r, "self-login done", issuerName, "subject", identity.Principal.Subject, "permissions", identity.Principal.Permissions)
	s.openLoginSession(w, r, identity.Principal, identity.IDToken, auditFields(""))
}

// oidcLimiterKey is the key of the login limiter for a self-login: as loginLimiterKey, with the
// issuer, so that the same name at two issuers counts apart.
func oidcLimiterKey(r *http.Request, issuerName, username string) string {
	address := r.RemoteAddr
	if host, _, err := net.SplitHostPort(address); err == nil {
		address = host
	}
	return address + "\x00oidc:" + issuerName + "\x00" + username
}
