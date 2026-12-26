package endpoints_test

import (
	"encoding/base64"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/endpoints"
	"github.com/nivekalara237/local-registry/internal/testutil"
)

// loginURL is the login route on the loopback, where plain http is accepted.
const loginURL = "http://localhost" + endpoints.SessionPath

// sessionConfig is the upload token, the user alice (password "alice-pw") and login sessions.
func sessionConfig(protectReads bool) endpoints.UploadConfig {
	return endpoints.UploadConfig{
		Token:        testutil.TestToken,
		ProtectReads: protectReads,
		Auth: &auth.AuthConfig{
			Type: auth.AuthMethodBasic,
			Basic: auth.BasicConfig{Users: []auth.BasicUser{
				{Username: "alice", Password: base64.StdEncoding.EncodeToString([]byte("alice-pw")), Scopes: auth.Scopes{"read", "publish"}},
			}},
			Session: auth.SessionConfig{Enable: true},
		},
	}
}

// login logs alice in and returns the session cookie, as the browser sends it back.
func login(t *testing.T, h http.Handler) string {
	t.Helper()
	rec, res := testutil.Do(t, h, testutil.Call{Method: "POST", Target: loginURL, Header: basicHeader("alice", "alice-pw")})
	if rec.Code != http.StatusOK || res["subject"] != "basic:alice" {
		t.Fatalf("login: status %d, body %s", rec.Code, rec.Body)
	}
	return sessionCookieOf(t, rec.Result().Cookies())
}

// sessionCookieOf returns "name=value" of the session cookie among cookies.
func sessionCookieOf(t *testing.T, cookies []*http.Cookie) string {
	t.Helper()
	for _, cookie := range cookies {
		if cookie.Name == endpoints.SessionCookieName {
			return cookie.Name + "=" + cookie.Value
		}
	}
	t.Fatal("no session cookie")
	return ""
}

func withCookie(cookie string) map[string]string { return map[string]string{"Cookie": cookie} }

func TestLoginCookieAttributes(t *testing.T) {
	_, h := readServer(t, sessionConfig(false))
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: loginURL, Header: basicHeader("alice", "alice-pw")})
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("login: status %d, Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	setCookie := rec.Header().Get("Set-Cookie")
	value, attributes, _ := strings.Cut(setCookie, ";")
	name, id, _ := strings.Cut(value, "=")
	if raw, err := base64.RawURLEncoding.DecodeString(id); name != endpoints.SessionCookieName || err != nil || len(raw) != 32 {
		t.Errorf("cookie %q: want %s=<32 bytes in base64url>", value, endpoints.SessionCookieName)
	}
	want := "Path=/; Max-Age=86400; HttpOnly; Secure; SameSite=Strict"
	if strings.TrimSpace(attributes) != want {
		t.Errorf("cookie attributes = %q, want %q", strings.TrimSpace(attributes), want)
	}
}

func TestCookieReadsProtectedRoutes(t *testing.T) {
	_, h := readServer(t, sessionConfig(true))
	cookie := login(t, h)

	if rec, res := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/whoami", Header: withCookie(cookie)}); rec.Code != http.StatusOK || res["subject"] != "basic:alice" {
		t.Fatalf("whoami with the cookie: status %d, body %s", rec.Code, rec.Body)
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/products", Header: withCookie(cookie)}); rec.Code != http.StatusOK {
		t.Fatalf("read with the cookie: status %d", rec.Code)
	}

	// A write with the cookie needs the anti-CSRF token of the session (see TestCookieWrites).
	put := testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v0.1.0/files/a.bin", Body: "x", Header: withCookie(cookie)}
	if rec, _ := testutil.Do(t, h, put); rec.Code != http.StatusForbidden {
		t.Fatalf("write with the cookie only: status %d, want 403", rec.Code)
	}
	put.Header["Authorization"] = basicHeader("alice", "alice-pw")["Authorization"]
	if rec, _ := testutil.Do(t, h, put); rec.Code != http.StatusCreated {
		t.Fatalf("write with the header: status %d, body %s", rec.Code, rec.Body)
	}
}

func TestCookieWrites(t *testing.T) {
	for _, protectReads := range []bool{false, true} {
		auditPath, h := readServer(t, sessionConfig(protectReads))
		rec, res := testutil.Do(t, h, testutil.Call{Method: "POST", Target: loginURL, Header: basicHeader("alice", "alice-pw")})
		cookie := sessionCookieOf(t, rec.Result().Cookies())
		csrfToken, _ := res["csrfToken"].(string)
		if len(csrfToken) != 43 {
			t.Fatalf("login answer: csrfToken %q, want 32 bytes in base64url", csrfToken)
		}
		// /whoami gives the token of the session of the cookie, and none to a header.
		if _, res := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/whoami", Header: withCookie(cookie)}); res["csrfToken"] != csrfToken {
			t.Errorf("whoami with the cookie: csrfToken %v, want the one of the login", res["csrfToken"])
		}
		if _, res := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/whoami", Header: basicHeader("alice", "alice-pw")}); res["csrfToken"] != nil {
			t.Errorf("whoami with the header: csrfToken %v, want none", res["csrfToken"])
		}

		put := func(token string) int {
			header := withCookie(cookie)
			if token != "" {
				header[endpoints.CSRFHeader] = token
			}
			rec, _ := testutil.Do(t, h, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v0.1.0/files/a.bin", Body: "x", Header: header})
			return rec.Code
		}
		if status := put(""); status != http.StatusForbidden {
			t.Errorf("protectReads %v, no token: status %d, want 403", protectReads, status)
		}
		if status := put(strings.Repeat("A", 43)); status != http.StatusForbidden {
			t.Errorf("protectReads %v, wrong token: status %d, want 403", protectReads, status)
		}
		if status := put(csrfToken); status != http.StatusCreated {
			t.Errorf("protectReads %v, with the token: status %d, want 201", protectReads, status)
		}

		var refused []map[string]any
		for _, event := range testutil.ReadAudit(t, auditPath) {
			if event["event"] == "csrf_refused" {
				refused = append(refused, event)
			}
			for _, value := range event {
				if text, ok := value.(string); ok && strings.Contains(text, csrfToken) {
					t.Errorf("the audit log reveals the anti-CSRF token: %v", event)
				}
			}
		}
		if len(refused) != 2 || refused[0]["reason"] != "token missing" || refused[1]["reason"] != "token mismatch" || refused[0]["subject"] != "basic:alice" {
			t.Errorf("protectReads %v: csrf_refused events = %v", protectReads, refused)
		}
	}
}

func TestLogout(t *testing.T) {
	auditPath, h := readServer(t, sessionConfig(true))
	cookie := login(t, h)

	rec, _ := testutil.Do(t, h, testutil.Call{Method: "DELETE", Target: loginURL, Header: withCookie(cookie)})
	if rec.Code != http.StatusNoContent || !strings.Contains(rec.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("logout: status %d, Set-Cookie %q", rec.Code, rec.Header().Get("Set-Cookie"))
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/products", Header: withCookie(cookie)}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("the old cookie still reads: status %d", rec.Code)
	}
	// Idempotent: without a session, still 204.
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "DELETE", Target: loginURL}); rec.Code != http.StatusNoContent {
		t.Fatalf("second logout: status %d", rec.Code)
	}
	events := eventsOf(t, auditPath)
	if !slices.Contains(events, "session_login") || !slices.Contains(events, "session_logout") {
		t.Errorf("audit events = %v", events)
	}
}

func TestLoginNeverReusesTheCookie(t *testing.T) {
	_, h := readServer(t, sessionConfig(true))
	first := login(t, h)
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: loginURL,
		Header: map[string]string{"Authorization": basicHeader("alice", "alice-pw")["Authorization"], "Cookie": first}})
	second := sessionCookieOf(t, rec.Result().Cookies())
	if second == first {
		t.Fatal("the login kept the session id the browser sent (fixation)")
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/products", Header: withCookie(first)}); rec.Code != http.StatusUnauthorized {
		t.Fatal("the session of the cookie sent with the login was kept")
	}
}

func TestLoginRefusals(t *testing.T) {
	_, h := readServer(t, sessionConfig(false))

	rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: "http://registry.example.com" + endpoints.SessionPath, Header: basicHeader("alice", "alice-pw")})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "sessions need https") {
		t.Errorf("plain http to another host: status %d, body %s", rec.Code, rec.Body)
	}
	tlsProxy := basicHeader("alice", "alice-pw")
	tlsProxy["X-Forwarded-Proto"] = "https"
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: "http://registry.example.com" + endpoints.SessionPath, Header: tlsProxy}); rec.Code != http.StatusOK {
		t.Errorf("behind a TLS reverse proxy: status %d", rec.Code)
	}

	rec, _ = testutil.Do(t, h, testutil.Call{Method: "POST", Target: loginURL, Header: basicHeader("alice", "wrong")})
	if rec.Code != http.StatusUnauthorized || len(rec.Header().Values("WWW-Authenticate")) != 2 {
		t.Errorf("wrong password: status %d, challenges %q", rec.Code, rec.Header().Values("WWW-Authenticate"))
	}
	if rec.Header().Get("Set-Cookie") != "" {
		t.Error("a refused login set a cookie")
	}

	// The web interface gets the Session challenge only: no login window of the browser.
	ui := basicHeader("alice", "wrong")
	ui[endpoints.UIRequestHeader] = endpoints.UIRequestValue
	rec, _ = testutil.Do(t, h, testutil.Call{Method: "POST", Target: loginURL, Header: ui})
	if challenges := rec.Header().Values("WWW-Authenticate"); rec.Code != http.StatusUnauthorized || !slices.Equal(challenges, []string{"Session"}) {
		t.Errorf("web interface: status %d, challenges %q", rec.Code, challenges)
	}
}

func TestLoginRateLimit(t *testing.T) {
	auditPath, h := readServer(t, sessionConfig(false))
	for range 5 {
		testutil.Do(t, h, testutil.Call{Method: "POST", Target: loginURL, Header: basicHeader("alice", "wrong")})
	}
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: loginURL, Header: basicHeader("alice", "alice-pw")})
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "60" {
		t.Fatalf("6th try: status %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	// Another user from the same address is not blocked.
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: loginURL, Token: testutil.TestToken}); rec.Code != http.StatusOK {
		t.Fatalf("login with the token: status %d", rec.Code)
	}
	for _, event := range testutil.ReadAudit(t, auditPath) {
		for _, value := range event {
			if text, ok := value.(string); ok && (strings.Contains(text, "alice-pw") || strings.Contains(text, testutil.TestToken)) {
				t.Errorf("the audit log reveals a secret: %v", event)
			}
		}
	}
}

func TestExpiredCookie(t *testing.T) {
	cfg := sessionConfig(true)
	cfg.Auth.Session.IdleTimeout = 50 * time.Millisecond
	auditPath, h := readServer(t, cfg)
	cookie := login(t, h)
	time.Sleep(80 * time.Millisecond)

	rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/products", Header: withCookie(cookie)})
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("expired cookie: status %d, Set-Cookie %q", rec.Code, rec.Header().Get("Set-Cookie"))
	}
	if !slices.Contains(eventsOf(t, auditPath), "session_expired") {
		t.Error("no session_expired event")
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/products", Header: withCookie("lr=x; " + endpoints.SessionCookieName + "=forged")}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("forged cookie: status %d", rec.Code)
	}
}

func TestCapabilitiesAuth(t *testing.T) {
	cases := []struct {
		name    string
		cfg     endpoints.UploadConfig
		schemes []any
		session bool
	}{
		{"no authentication", endpoints.UploadConfig{}, []any{}, false},
		{"token", endpoints.UploadConfig{Token: testutil.TestToken}, []any{"bearer"}, false},
		{"basic with sessions", sessionConfig(false), []any{"basic", "bearer"}, true},
	}
	for _, tc := range cases {
		_, h := readServer(t, tc.cfg)
		_, res := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/capabilities"})
		authBlock, _ := res["auth"].(map[string]any)
		schemes, _ := authBlock["schemes"].([]any)
		if _, hasOIDC := authBlock["oidc"]; !slices.Equal(schemes, tc.schemes) || authBlock["session"] != tc.session || hasOIDC {
			t.Errorf("%s: auth = %v", tc.name, res["auth"])
		}
	}
}

func TestSessionsOffAddNoRoute(t *testing.T) {
	cfg := sessionConfig(false)
	cfg.Auth.Session.Enable = false
	_, h := readServer(t, cfg)
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: loginURL, Header: basicHeader("alice", "alice-pw")}); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /auth/session without sessions: status %d, want 404", rec.Code)
	}
	ui := map[string]string{endpoints.UIRequestHeader: endpoints.UIRequestValue}
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/whoami", Header: ui})
	if challenges := rec.Header().Values("WWW-Authenticate"); len(challenges) != 2 {
		t.Fatalf("without sessions, the challenges stay Basic and Bearer: %q", challenges)
	}
}

// eventsOf lists the audit events recorded at auditPath, in order.
func eventsOf(t *testing.T, auditPath string) []string {
	t.Helper()
	var events []string
	for _, event := range testutil.ReadAudit(t, auditPath) {
		events = append(events, event["event"].(string))
	}
	return events
}
