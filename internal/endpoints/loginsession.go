package endpoints

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/auth/provider"
	"github.com/nivekalara237/local-registry/internal/auth/session"
	"github.com/nivekalara237/local-registry/internal/core"
)

const (
	// SessionPath is the login route of the web interface: POST logs in, DELETE logs out.
	SessionPath = "/auth/session"
	// SessionCookieName is the cookie of a login session. The __Host- prefix makes the browser
	// refuse it unless it is Secure, has Path=/ and no Domain: no subdomain can set or read it.
	SessionCookieName = "__Host-lr_session"
	// UIRequestHeader with the value UIRequestValue, marks a request of the web interface: a
	// 401 then announces the Session scheme instead of Basic, so the browser shows no login
	// window of its own.
	UIRequestHeader = "X-Requested-With"
	UIRequestValue  = "localreui"
	// CSRFHeader carries the anti-CSRF token of the session (csrfToken of the login answer and
	// of /whoami) on a write authenticated by the session cookie.
	CSRFHeader = "X-CSRF-Token"
	// sessionChallenge is the WWW-Authenticate of a 401 to the web interface in session mode.
	sessionChallenge = "Session"
)

// loginSessions are the login sessions of the web interface (auth.session.enable).
type loginSessions struct {
	store   *session.Store
	limiter *session.LoginLimiter
}

// LoginSessionsEnabled reports whether the server opens login sessions: auth.session.enable,
// and an authentication to log in with.
func (cfg UploadConfig) LoginSessionsEnabled() bool {
	if cfg.Auth == nil || !cfg.Auth.Session.Enable {
		return false
	}
	authConfig := *cfg.Auth
	authConfig.Token.Value = cfg.Token
	chain, err := provider.New(authConfig)
	return err == nil && chain.Enabled()
}

// newLoginSessions returns the login sessions of cfg, nil when they are disabled.
func newLoginSessions(cfg UploadConfig) *loginSessions {
	if !cfg.LoginSessionsEnabled() {
		return nil
	}
	return &loginSessions{store: session.NewStore(cfg.Auth.Session), limiter: session.NewLoginLimiter()}
}

// addLoginSessionRoutes registers the login and the logout of the web interface, and the purge
// of the expired sessions while the server serves. Without login sessions, nothing: the
// routes answer 404, as before.
//
//	POST   /auth/session   Authorization: Basic or Bearer → 200, Set-Cookie, the caller (as /whoami)
//	DELETE /auth/session   → 204, the session ended and the cookie cleared
func (s *uploader) addLoginSessionRoutes() {
	if s.loginSessions == nil {
		return
	}
	sessions := s.loginSessions
	s.reg.Background = append(s.reg.Background, func(ctx context.Context) { sessions.store.Run(ctx, sessions.limiter) })
	s.reg.Mux.HandleFunc("POST "+SessionPath, s.login)
	s.reg.Mux.HandleFunc("DELETE "+SessionPath, s.logout)
}

// login opens a session for the credentials of the Authorization header and sets its cookie.
// It refuses a plain http request to another host than the loopback (the password would travel
// in clear, and a browser would drop the Secure cookie), and slows down password guessing.
func (s *uploader) login(w http.ResponseWriter, r *http.Request) {
	sessions := s.loginSessions
	w.Header().Set("Cache-Control", "no-store")
	if !isSecureRequest(r) && !isLoopbackHost(r.Host) {
		s.recordLoginFailure(r, http.StatusBadRequest, "sessions need https", "")
		core.WriteError(w, r, core.Errorf(http.StatusBadRequest, "sessions need https"))
		return
	}
	limiterKey := loginLimiterKey(r)
	if wait := sessions.limiter.Wait(limiterKey); wait > 0 {
		s.recordLoginFailure(r, http.StatusTooManyRequests, "too many failed logins", "")
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		core.WriteError(w, r, core.Errorf(http.StatusTooManyRequests, "too many failed logins: retry later"))
		return
	}
	principal, err := s.authorize(r)
	if err != nil {
		status, message := core.ErrorStatus(err)
		if status == http.StatusUnauthorized {
			sessions.limiter.Fail(limiterKey)
		}
		s.recordLoginFailure(r, status, message, refusalReason(err))
		s.writeAuthError(w, r, err)
		return
	}
	sessions.limiter.Succeed(limiterKey)
	s.openLoginSession(w, r, principal, "", nil)
}

// openLoginSession opens a login session for principal (see startLoginSession) and answers 200
// with the caller, as /whoami.
func (s *uploader) openLoginSession(w http.ResponseWriter, r *http.Request, principal *auth.Principal, idToken string, extra map[string]any) {
	if created := s.startLoginSession(w, r, principal, idToken, extra); created != nil {
		caller := whoAmIOf(principal)
		caller.CSRFToken = created.CSRFToken
		core.WriteJSON(w, http.StatusOK, caller)
	}
}

// startLoginSession opens a login session for principal, sets its cookie and records a
// session_login event, with the extra audit fields, if any, and returns the session. idToken is
// the ID token of an OIDC login, kept in the session for the logout at the issuer ("" for the
// other logins). It answers 500 and returns nil when the session cannot be opened; the caller
// answers otherwise.
func (s *uploader) startLoginSession(w http.ResponseWriter, r *http.Request, principal *auth.Principal, idToken string, extra map[string]any) *session.Session {
	sessions := s.loginSessions
	// The id is always new: the session of a cookie sent with the login ends (fixation).
	if previous, err := r.Cookie(SessionCookieName); err == nil {
		sessions.store.Delete(previous.Value)
	}
	id, created, err := sessions.store.CreateWithIDToken(*principal, idToken)
	if err != nil {
		core.WriteError(w, r, core.Errorf(http.StatusInternalServerError, "cannot open a session"))
		return nil
	}
	setSessionCookie(w, id, created.ExpiresAt.Sub(created.CreatedAt))
	r = r.WithContext(auth.WithPrincipal(r.Context(), principal))
	fields := sessionAuditFields(r, principal)
	for key, value := range extra {
		fields[key] = value
	}
	s.reg.Audit.Record(r, "session_login", fields)
	return created
}

// logout ends the session of the cookie, if any, and clears the cookie. It always answers 204,
// so it can be called twice, or after the session expired.
func (s *uploader) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(SessionCookieName); err == nil {
		if ended := s.loginSessions.store.Delete(cookie.Value); ended != nil {
			s.reg.Audit.Record(r, "session_logout", sessionAuditFields(r, &ended.Principal))
		}
	}
	clearSessionCookie(w)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// authenticateCaller checks the caller of a request: the Authorization header first, as
// authenticate; without it, the session cookie. A read (GET or HEAD) needs the cookie only; a
// write also needs the anti-CSRF token of the session in CSRFHeader, otherwise 403 and a
// csrf_refused event: a page of another site makes the browser send the cookie, but cannot
// read the token. An unknown or expired cookie answers 401 and clears the cookie. Without a
// header nor a cookie, it answers as authenticate.
func (s *uploader) authenticateCaller(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	if s.loginSessions == nil || r.Header.Get("Authorization") != "" {
		return s.authenticate(w, r)
	}
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil {
		return s.authenticate(w, r)
	}
	found, state := s.loginSessions.store.Lookup(cookie.Value)
	switch state {
	case session.Valid:
		if !isReadMethod(r.Method) && !s.checkCSRF(w, r, found) {
			return r, false
		}
		debugAuthenticated(r, &found.Principal, "session cookie")
		ctx := auth.WithPrincipal(r.Context(), &found.Principal)
		return r.WithContext(context.WithValue(ctx, csrfTokenKey{}, found.CSRFToken)), true
	case session.Expired:
		slog.DebugContext(r.Context(), "auth: session expired: idle or absolute timeout reached, or the credentials of the login ended",
			"subject", found.Principal.Subject, "method", r.Method, "path", r.URL.Path)
		s.reg.Audit.Record(r, "session_expired", sessionAuditFields(r, &found.Principal))
	default:
		slog.DebugContext(r.Context(), "auth: session cookie unknown: logged out, purged after expiry, or opened before a restart or on another instance",
			"method", r.Method, "path", r.URL.Path)
	}
	clearSessionCookie(w)
	unauthorized := core.Errorf(http.StatusUnauthorized, "session expired or unknown: log in again")
	s.auditAuthFailure(r, unauthorized)
	s.writeAuthError(w, r, unauthorized)
	return r, false
}

// checkCSRF reports whether the write r, authenticated by the cookie of current, carries the
// anti-CSRF token of the session. Otherwise it answers 403 and records a csrf_refused event,
// with the caller but never a token.
func (s *uploader) checkCSRF(w http.ResponseWriter, r *http.Request, current *session.Session) bool {
	sent := r.Header.Get(CSRFHeader)
	if sent != "" && subtle.ConstantTimeCompare([]byte(sent), []byte(current.CSRFToken)) == 1 {
		return true
	}
	reason := "token missing"
	if sent != "" {
		reason = "token mismatch"
	}
	slog.DebugContext(r.Context(), "auth: write with the session cookie refused: "+CSRFHeader+" "+reason,
		"subject", current.Principal.Subject, "method", r.Method, "path", r.URL.Path)
	fields := sessionAuditFields(r, &current.Principal)
	fields["method"], fields["path"], fields["status"], fields["reason"] = r.Method, r.URL.Path, http.StatusForbidden, reason
	s.reg.Audit.Record(r, "csrf_refused", fields)
	core.WriteError(w, r, core.Errorf(http.StatusForbidden, "%s required: a write with the session cookie must send the csrfToken of the login or of /whoami", CSRFHeader))
	return false
}

// csrfTokenKey keeps in the request context the anti-CSRF token of the session that
// authenticated it, for /whoami.
type csrfTokenKey struct{}

// csrfTokenOf returns the anti-CSRF token of the session that authenticated r, "" when r was
// not authenticated by a session cookie.
func csrfTokenOf(r *http.Request) string {
	token, _ := r.Context().Value(csrfTokenKey{}).(string)
	return token
}

// isReadMethod reports whether method only reads: GET or HEAD.
func isReadMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead
}

// recordLoginFailure audits a refused login, with the user name tried but never a secret.
func (s *uploader) recordLoginFailure(r *http.Request, status int, message, reason string) {
	fields := map[string]any{}
	if username, _, ok := r.BasicAuth(); ok {
		fields["username"] = username
	}
	s.recordLoginFailureWith(r, status, message, reason, fields)
}

// recordLoginFailureWith audits a refused login with fields, such as the user name tried and
// the issuer of an OIDC login; never a secret.
func (s *uploader) recordLoginFailureWith(r *http.Request, status int, message, reason string, fields map[string]any) {
	fields["status"], fields["error"], fields["user_agent"] = status, message, r.UserAgent()
	if reason != "" {
		fields["reason"] = reason
	}
	s.reg.Audit.Record(r, "session_login_failed", fields)
}

// sessionAuditFields name the caller of a session event: subject, and the browser. Never the
// cookie, the session id, its hash, nor the Authorization header.
func sessionAuditFields(r *http.Request, principal *auth.Principal) map[string]any {
	return map[string]any{"subject": principal.Subject, "user_agent": r.UserAgent()}
}

// loginLimiterKey is the key of the login limiter: the TCP peer and the Basic user name ("" for
// a token). X-Forwarded-For is not trusted: behind a reverse proxy, all clients share its address.
func loginLimiterKey(r *http.Request) string {
	address := r.RemoteAddr
	if host, _, err := net.SplitHostPort(address); err == nil {
		address = host
	}
	username, _, _ := r.BasicAuth()
	return address + "\x00" + username
}

// setSessionCookie sends the cookie of session id, valid for maxAge at most.
func setSessionCookie(w http.ResponseWriter, id string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookieName, Value: id, Path: "/", MaxAge: int(maxAge.Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

// clearSessionCookie asks the browser to delete the session cookie.
func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookieName, Value: "", Path: "/", MaxAge: -1,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

// isSecureRequest reports whether the client reached the server over https: directly, or
// through a TLS reverse proxy that says so in X-Forwarded-Proto.
func isSecureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// isLoopbackHost reports whether host (a Host header, with or without port) names this
// machine: localhost, *.localhost or a loopback address. Browsers accept Secure cookies there
// over plain http (Safari excepted).
func isLoopbackHost(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	host = strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
