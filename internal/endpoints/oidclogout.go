package endpoints

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"html/template"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/auth/oidc"
	"github.com/nivekalara237/local-registry/internal/auth/session"
	"github.com/nivekalara237/local-registry/internal/core"
)

// The logout at the issuer (OpenID Connect RP-Initiated Logout 1.0). The local logout,
// DELETE /auth/session, does not change: this is a second action of the web interface.
//
//	POST /auth/oidc/{name}/logout           form csrf_token, return_to → the session ends, then
//	                                        the browser goes to the end_session_endpoint
//	GET  /auth/oidc/{name}/logout/callback  ?state → 303 to the web interface, with logout=done
const (
	// oidcLogoutPattern logs the person out of the server and of the issuer {name}.
	oidcLogoutPattern = "POST " + OIDCPathPrefix + "{name}/logout"
	// oidcLogoutCallbackPattern is where the issuer sends the browser back after the logout.
	oidcLogoutCallbackPattern = "GET " + OIDCPathPrefix + "{name}/logout/callback"
	// LogoutParameter tells the web interface that the logout at the issuer is done:
	// logout=done.
	LogoutParameter = "logout"
	// LogoutDone is the value of LogoutParameter.
	LogoutDone = "done"
	// LogoutErrorParameter tells the web interface that the logout at the issuer was refused:
	// logout_error=failed. The audit log or the log of the server says why.
	LogoutErrorParameter = "logout_error"
	// LogoutFailed is the value of LogoutErrorParameter.
	LogoutFailed = "failed"
	// LogoutCSRFField is the form field of the logout that repeats the csrfToken of the session:
	// the form is a navigation, which cannot send the CSRFHeader.
	LogoutCSRFField = "csrf_token"
	// logoutRequestLimit bounds the form of a logout.
	logoutRequestLimit = 4 << 10
)

// IsOIDCLogoutPath reports whether path is the logout route of an OIDC issuer, such as
// /auth/oidc/keycloak/logout: only the allowed origins may call it from a browser.
func IsOIDCLogoutPath(path string) bool {
	rest, found := strings.CutPrefix(path, OIDCPathPrefix)
	if !found {
		return false
	}
	name, action, found := strings.Cut(rest, "/")
	return found && name != "" && action == "logout"
}

// oidcLogout logs the person out of the server, then of the issuer {name}. The web interface
// submits a form (a navigation, not a fetch) with the csrfToken of the session and return_to.
//
// With a session of this issuer and its csrfToken, the session ends, and the browser posts its
// ID token to the end_session_endpoint as id_token_hint: the issuer logs the person out without
// asking. A wrong csrfToken, or a session of another kind, keeps the session and goes back to
// the web interface with logout_error=failed. Without a session (expired, or the server
// restarted), the browser still goes to the issuer, without id_token_hint: the issuer asks the
// person to confirm, so a page of another site cannot log anybody out silently.
//
// Either way, the browser goes to the issuer from a page of this server (writeLogoutForm), never
// by a redirect: the form-action of the web interface's CSP applies to the redirects that
// follow its form, and it cannot know the address of every issuer.
func (s *uploader) oidcLogout(w http.ResponseWriter, r *http.Request) {
	issuerName := r.PathValue("name")
	setLoginHeaders(w)
	if !isSecureRequest(r) && !isLoopbackHost(r.Host) {
		core.WriteError(w, r, core.Errorf(http.StatusBadRequest, "sessions need https"))
		return
	}
	if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != "application/x-www-form-urlencoded" {
		core.WriteError(w, r, core.Errorf(http.StatusUnsupportedMediaType, "submit the logout as a form (Content-Type: application/x-www-form-urlencoded)"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, logoutRequestLimit)
	if err := r.ParseForm(); err != nil {
		core.WriteError(w, r, core.Errorf(http.StatusBadRequest, "invalid form"))
		return
	}
	returnTo, err := oidc.CleanReturnTo(r.PostForm.Get("return_to"))
	if err != nil {
		core.WriteError(w, r, core.Errorf(http.StatusBadRequest, "%v", err))
		return
	}
	failed := func() {
		debugOIDC(r, "logout failed: back to the web interface with "+LogoutErrorParameter+"="+LogoutFailed, issuerName)
		http.Redirect(w, r, s.uiAddressWith(returnTo, LogoutErrorParameter, LogoutFailed), http.StatusSeeOther)
	}

	sessionID, current := s.logoutSession(r)
	if current != nil {
		if !isSessionOf(current, issuerName) {
			debugOIDC(r, "logout refused: the session was not opened by this issuer", issuerName, "subject", current.Principal.Subject)
			failed()
			return
		}
		if !s.checkLogoutCSRF(r, current) {
			failed()
			return
		}
	}
	idToken := ""
	if current != nil {
		idToken = current.IDToken
	}
	logout, err := s.oidc.BeginLogout(r.Context(), issuerName, returnTo, idToken)
	switch {
	case errors.Is(err, oidc.ErrNoLogin), errors.Is(err, oidc.ErrNoLogout):
		core.WriteError(w, r, core.Errorf(http.StatusNotFound, "no logout at issuer %q", issuerName))
		return
	case errors.Is(err, oidc.ErrBusy):
		w.Header().Set("Retry-After", "60")
		core.WriteError(w, r, core.Errorf(http.StatusServiceUnavailable, "%v", err))
		return
	case err != nil:
		// The session is kept: the web interface can still offer the local logout.
		slog.Warn("oidc logout: identity provider unavailable", "issuer", issuerName, "error", err)
		failed()
		return
	}

	debugOIDC(r, "logout sent to the issuer", issuerName, "session", current != nil,
		"end_session_endpoint", withoutQuery(logout.EndSession), "id_token_hint", logout.Parameters.Has("id_token_hint"),
		"post_logout_redirect_uri", logout.Parameters.Get("post_logout_redirect_uri"))
	if current != nil {
		if ended := s.loginSessions.store.Delete(sessionID); ended != nil {
			fields := sessionAuditFields(r, &ended.Principal)
			fields["provider_logout"], fields["issuer"] = true, issuerName
			s.reg.Audit.Record(r, "session_logout", fields)
		}
	}
	clearSessionCookie(w)
	s.writeLogoutForm(w, r, logout)
}

// logoutSession returns the id and the session of the cookie of r, nil when there is none or
// it expired (an expired session is audited, as any request would).
func (s *uploader) logoutSession(r *http.Request) (string, *session.Session) {
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil {
		return "", nil
	}
	found, state := s.loginSessions.store.Lookup(cookie.Value)
	switch state {
	case session.Valid:
		return cookie.Value, found
	case session.Expired:
		s.reg.Audit.Record(r, "session_expired", sessionAuditFields(r, &found.Principal))
	}
	return "", nil
}

// isSessionOf reports whether current was opened by an OIDC login with the issuer named
// issuerName: its subject is oauth2:<issuer name>:<sub>.
func isSessionOf(current *session.Session, issuerName string) bool {
	return current.Principal.Method == auth.AuthMethodOIDC &&
		strings.HasPrefix(current.Principal.Subject, "oauth2:"+issuerName+":")
}

// checkLogoutCSRF reports whether the form of the logout r repeats the csrfToken of current.
// Otherwise it records a csrf_refused event, with the caller but never a token: a page of
// another site makes the browser send the cookie, but cannot read the token.
func (s *uploader) checkLogoutCSRF(r *http.Request, current *session.Session) bool {
	sent := r.PostForm.Get(LogoutCSRFField)
	if sent != "" && subtle.ConstantTimeCompare([]byte(sent), []byte(current.CSRFToken)) == 1 {
		return true
	}
	reason := "token missing"
	if sent != "" {
		reason = "token mismatch"
	}
	fields := sessionAuditFields(r, &current.Principal)
	fields["method"], fields["path"], fields["status"], fields["reason"] = r.Method, r.URL.Path, http.StatusSeeOther, reason
	s.reg.Audit.Record(r, "csrf_refused", fields)
	return false
}

// oidcLogoutCallback is where the issuer sends the browser back after the logout: it forgets
// the state, and sends the browser to the web interface, at the return_to of the logout, with
// logout=done. An unknown state brings it to the root of the web interface: the state grants
// nothing, it only says where to go.
func (s *uploader) oidcLogoutCallback(w http.ResponseWriter, r *http.Request) {
	issuerName := r.PathValue("name")
	setLoginHeaders(w)
	returnTo, err := s.oidc.FinishLogout(issuerName, r.URL.Query().Get("state"))
	debugOIDC(r, "logout callback", issuerName, "state_known", err == nil, "error", r.URL.Query().Get("error"))
	if err != nil {
		core.WriteError(w, r, core.Errorf(http.StatusNotFound, "no logout at issuer %q", issuerName))
		return
	}
	http.Redirect(w, r, s.uiAddressWith(returnTo, LogoutParameter, LogoutDone), http.StatusSeeOther)
}

// logoutFormScript submits the logout form as soon as the page loads. It is fixed, so that the
// Content-Security-Policy allows it by its hash, and nothing else.
const logoutFormScript = `document.getElementById("logout").submit();`

// logoutFormScriptHash is the CSP source of logoutFormScript.
var logoutFormScriptHash = func() string {
	sum := sha256.Sum256([]byte(logoutFormScript))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}()

// logoutFormPage posts the logout parameters to the end_session_endpoint: the ID token, when
// there is one, goes in the body of a POST, never in a URL (history, logs of the issuer,
// Referer). Without JavaScript, the person clicks Continue.
var logoutFormPage = template.Must(template.New("logout").Parse(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="referrer" content="no-referrer"><title>Logging out</title></head>
<body>
<form id="logout" method="post" action="{{.Action}}">
{{range .Fields}}<input type="hidden" name="{{.Name}}" value="{{.Value}}">
{{end}}<noscript><p>Logging out of the identity provider.</p><button type="submit">Continue</button></noscript>
</form>
<script>` + logoutFormScript + `</script>
</body>
</html>
`))

// logoutFormField is one hidden field of logoutFormPage.
type logoutFormField struct{ Name, Value string }

// writeLogoutForm answers the page that posts logout to the issuer. Its Content-Security-Policy
// runs logoutFormScript only, and lets the form go to the issuer and, through the redirects
// that follow (some browsers check them too), to the logout callback and the web interface.
func (s *uploader) writeLogoutForm(w http.ResponseWriter, r *http.Request, logout *oidc.LogoutRequest) {
	names := make([]string, 0, len(logout.Parameters))
	for name := range logout.Parameters {
		names = append(names, name)
	}
	slices.Sort(names)
	fields := make([]logoutFormField, 0, len(names))
	for _, name := range names {
		fields = append(fields, logoutFormField{Name: name, Value: logout.Parameters.Get(name)})
	}
	formActions := []string{}
	for _, address := range []string{logout.EndSession, logout.Parameters.Get("post_logout_redirect_uri"), s.uiAddressWith("/", "", "")} {
		if origin := originOf(address); origin != "" && !slices.Contains(formActions, origin) {
			formActions = append(formActions, origin)
		}
	}
	header := w.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Content-Security-Policy", "default-src 'none'; script-src "+logoutFormScriptHash+
		"; form-action "+strings.Join(formActions, " ")+"; frame-ancestors 'none'; base-uri 'none'")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("X-Frame-Options", "DENY")
	w.WriteHeader(http.StatusOK)
	data := struct {
		Action string
		Fields []logoutFormField
	}{Action: logout.EndSession, Fields: fields}
	if err := logoutFormPage.Execute(w, data); err != nil {
		slog.Warn("oidc logout: cannot write the logout page", "path", r.URL.Path, "error", err)
	}
}

// originOf returns the origin (scheme://host[:port]) of an absolute address, "" otherwise.
func originOf(address string) string {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}
