package endpoints_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/endpoints"
	"github.com/nivekalara237/local-registry/internal/testutil"
)

const logoutURL = "http://localhost/auth/oidc/kc/logout"

// oidcSession logs alice in by self-login and returns her session cookie and csrfToken.
func oidcSession(t *testing.T, h http.Handler) (cookie, csrfToken string) {
	t.Helper()
	rec := selfLogin(t, h, selfLoginURL, `{"username":"alice","password":"alice-pw"}`)
	var caller endpoints.WhoAmI
	if err := json.Unmarshal(rec.Body.Bytes(), &caller); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("self-login: status %d, body %s", rec.Code, rec.Body)
	}
	return sessionCookieOf(t, rec.Result().Cookies()), caller.CSRFToken
}

// postLogout submits the logout form, with cookie when not empty.
func postLogout(t *testing.T, h http.Handler, cookie string, form url.Values) *http.Response {
	t.Helper()
	header := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	if cookie != "" {
		header["Cookie"] = cookie
	}
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: logoutURL, Body: form.Encode(), Header: header})
	return rec.Result()
}

// hiddenFields reads the hidden fields of the logout page.
func hiddenFields(page string) url.Values {
	fields := url.Values{}
	for _, match := range regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`).FindAllStringSubmatch(page, -1) {
		fields.Set(html.UnescapeString(match[1]), html.UnescapeString(match[2]))
	}
	return fields
}

func TestOIDCLogout(t *testing.T) {
	fake := newFakeIdP(t)
	auditPath, h := readServer(t, oidcConfig(fake))
	cookie, csrfToken := oidcSession(t, h)
	idToken := fake.issuedIDToken()

	// /whoami never shows the ID token kept in the session.
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/whoami", Header: withCookie(cookie)}); strings.Contains(rec.Body.String(), idToken) {
		t.Fatal("/whoami reveals the ID token")
	}

	response := postLogout(t, h, cookie, url.Values{endpoints.LogoutCSRFField: {csrfToken}, "return_to": {"/products/bridge"}})
	page := readBody(t, response)
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/html") ||
		response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("logout: status %d, headers %v, body %s", response.StatusCode, response.Header, page)
	}
	// The ID token goes in the body of a POST to the issuer, never in a URL.
	if !strings.Contains(page, `<form id="logout" method="post" action="`+fake.server.URL+`/logout">`) {
		t.Errorf("logout page without the form to the issuer:\n%s", page)
	}
	fields := hiddenFields(page)
	if fields.Get("id_token_hint") != idToken || fields.Get("client_id") != oidcClientID ||
		fields.Get("post_logout_redirect_uri") != "https://registry.example.com/auth/oidc/kc/logout/callback" || len(fields.Get("state")) != 43 {
		t.Errorf("logout fields = %v", fields)
	}
	if strings.Contains(response.Header.Get("Location"), idToken) {
		t.Error("the ID token is in a URL")
	}

	// The CSP runs the script of the page only, and lets the form go to the issuer, the logout
	// callback and the web interface.
	csp := response.Header.Get("Content-Security-Policy")
	script := regexp.MustCompile(`<script>(.*)</script>`).FindStringSubmatch(page)
	if script == nil {
		t.Fatalf("no script in the logout page:\n%s", page)
	}
	sum := sha256.Sum256([]byte(script[1]))
	for _, want := range []string{"default-src 'none'", "script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'",
		"form-action " + fake.server.URL + " https://registry.example.com https://ui.example.com", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q: want %q", csp, want)
		}
	}

	// The session ended, here and in the audit log.
	if !strings.Contains(strings.Join(response.Header.Values("Set-Cookie"), "\n"), endpoints.SessionCookieName+"=; Path=/; Max-Age=0") {
		t.Errorf("the session cookie is not cleared: %q", response.Header.Values("Set-Cookie"))
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/whoami", Header: withCookie(cookie)}); rec.Code != http.StatusUnauthorized {
		t.Errorf("whoami after the logout: status %d", rec.Code)
	}
	var logout map[string]any
	for _, event := range testutil.ReadAudit(t, auditPath) {
		if event["event"] == "session_logout" {
			logout = event
		}
		raw, _ := json.Marshal(event)
		if strings.Contains(string(raw), idToken) || strings.Contains(string(raw), csrfToken) {
			t.Errorf("the audit log reveals a token: %v", event)
		}
	}
	if logout["provider_logout"] != true || logout["issuer"] != "kc" || logout["subject"] != "oauth2:kc:u-alice" {
		t.Errorf("session_logout = %v", logout)
	}

	// The issuer sends the browser back: to the page of the logout, once.
	callback := "http://localhost/auth/oidc/kc/logout/callback?state=" + url.QueryEscape(fields.Get("state"))
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: callback})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "https://ui.example.com/ui/products/bridge?logout=done" ||
		rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("logout callback: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	rec, _ = testutil.Do(t, h, testutil.Call{Method: "GET", Target: callback})
	if rec.Header().Get("Location") != "https://ui.example.com/ui/?logout=done" {
		t.Errorf("logout callback replayed: Location %q", rec.Header().Get("Location"))
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "http://localhost/auth/oidc/absent/logout/callback?state=x"}); rec.Code != http.StatusNotFound {
		t.Errorf("logout callback of an unknown issuer: status %d", rec.Code)
	}
}

// TestOIDCLogoutWithoutSession checks that without a session, the browser still goes to the
// issuer, from the page of the server (never by a redirect, which the CSP of the web interface
// would block), without id_token_hint: the issuer asks the person to confirm.
func TestOIDCLogoutWithoutSession(t *testing.T) {
	fake := newFakeIdP(t)
	_, h := readServer(t, oidcConfig(fake))
	for name, cookie := range map[string]string{"no cookie": "", "unknown session": endpoints.SessionCookieName + "=gone"} {
		response := postLogout(t, h, cookie, url.Values{"return_to": {"/"}})
		page := readBody(t, response)
		fields := hiddenFields(page)
		if response.StatusCode != http.StatusOK || response.Header.Get("Location") != "" ||
			!strings.Contains(page, `action="`+fake.server.URL+`/logout"`) ||
			fields.Has("id_token_hint") || fields.Get("client_id") != oidcClientID || fields.Get("state") == "" ||
			fields.Get("post_logout_redirect_uri") != "https://registry.example.com/auth/oidc/kc/logout/callback" {
			t.Errorf("%s: status %d, fields %v", name, response.StatusCode, fields)
		}
	}
}

func TestOIDCLogoutRefusals(t *testing.T) {
	fake := newFakeIdP(t)
	auditPath, h := readServer(t, oidcConfig(fake))
	cookie, csrfToken := oidcSession(t, h)
	failed := "https://ui.example.com/ui/products?logout_error=failed"

	// A wrong or missing csrfToken keeps the session, and the person stays at the issuer.
	for reason, form := range map[string]url.Values{
		"token mismatch": {endpoints.LogoutCSRFField: {"forged"}, "return_to": {"/products"}},
		"token missing":  {"return_to": {"/products"}},
	} {
		response := postLogout(t, h, cookie, form)
		if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != failed {
			t.Errorf("%s: status %d, Location %q", reason, response.StatusCode, response.Header.Get("Location"))
		}
		events := testutil.ReadAudit(t, auditPath)
		if last := events[len(events)-1]; last["event"] != "csrf_refused" || last["reason"] != reason || last["subject"] != "oauth2:kc:u-alice" {
			t.Errorf("%s: audit = %v", reason, last)
		}
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/whoami", Header: withCookie(cookie)}); rec.Code != http.StatusOK {
		t.Errorf("the session ended on a refused logout: status %d", rec.Code)
	}

	// A session of another kind (the upload token) is not logged out at the issuer.
	rec, res := testutil.Do(t, h, testutil.Call{Method: "POST", Target: loginURL, Header: map[string]string{"Authorization": "Bearer " + testutil.TestToken}})
	if rec.Code != http.StatusOK {
		t.Fatalf("token login: status %d, body %s", rec.Code, rec.Body)
	}
	tokenCookie := sessionCookieOf(t, rec.Result().Cookies())
	response := postLogout(t, h, tokenCookie, url.Values{endpoints.LogoutCSRFField: {res["csrfToken"].(string)}, "return_to": {"/products"}})
	if response.Header.Get("Location") != failed {
		t.Errorf("token session: status %d, Location %q", response.StatusCode, response.Header.Get("Location"))
	}

	form := url.Values{endpoints.LogoutCSRFField: {csrfToken}}
	cases := map[string]struct {
		call testutil.Call
		want int
	}{
		"json body": {testutil.Call{Method: "POST", Target: logoutURL, Body: `{}`, Header: map[string]string{"Content-Type": "application/json", "Cookie": cookie}}, http.StatusUnsupportedMediaType},
		"open redirect": {testutil.Call{Method: "POST", Target: logoutURL, Body: form.Encode() + "&return_to=%2F%2Fevil.example.com",
			Header: map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Cookie": cookie}}, http.StatusBadRequest},
		"unknown issuer": {testutil.Call{Method: "POST", Target: "http://localhost/auth/oidc/absent/logout", Body: form.Encode(),
			Header: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}}, http.StatusNotFound},
		"http": {testutil.Call{Method: "POST", Target: "http://registry.example.com/auth/oidc/kc/logout", Body: form.Encode(),
			Header: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}}, http.StatusBadRequest},
		"form too large": {testutil.Call{Method: "POST", Target: logoutURL, Body: "return_to=/" + strings.Repeat("a", 5000),
			Header: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}}, http.StatusBadRequest},
	}
	for name, tc := range cases {
		if rec, _ := testutil.Do(t, h, tc.call); rec.Code != tc.want {
			t.Errorf("%s: status %d, want %d (body %s)", name, rec.Code, tc.want, rec.Body)
		}
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/whoami", Header: withCookie(cookie)}); rec.Code != http.StatusOK {
		t.Errorf("the session ended on a refused logout: status %d", rec.Code)
	}
}

// TestOIDCLogoutNotOffered checks an issuer without end_session_endpoint (Dex): 404, and the
// session stays, so the web interface can still log out locally.
// TestOIDCLogoutEdgeCases checks a logout with an expired session (it goes on, without the
// ID token), with too many logins in progress, and with the issuer out of reach (back to the
// web interface with logout_error).
func TestOIDCLogoutEdgeCases(t *testing.T) {
	fake := newFakeIdP(t)
	config := oidcConfig(fake)
	config.Auth.Session.IdleTimeout = time.Millisecond
	auditPath, h := readServer(t, config)
	cookie, csrfToken := oidcSession(t, h)
	time.Sleep(5 * time.Millisecond)
	response := postLogout(t, h, cookie, url.Values{endpoints.LogoutCSRFField: {csrfToken}})
	if page := readBody(t, response); response.StatusCode != http.StatusOK || hiddenFields(page).Has("id_token_hint") {
		t.Errorf("logout of an expired session: status %d, fields %v", response.StatusCode, hiddenFields(page))
	}
	expired := false
	for _, event := range testutil.ReadAudit(t, auditPath) {
		expired = expired || event["event"] == "session_expired"
	}
	if !expired {
		t.Error("no session_expired event")
	}

	_, busy := readServer(t, oidcConfig(fake))
	for range 1000 {
		testutil.Do(t, busy, testutil.Call{Method: "GET", Target: "http://localhost/auth/oidc/kc/login"})
	}
	if response := postLogout(t, busy, "", url.Values{}); response.StatusCode != http.StatusServiceUnavailable || response.Header.Get("Retry-After") != "60" {
		t.Errorf("logout beyond the logins in progress: status %d", response.StatusCode)
	}

	down := newFakeIdP(t)
	_, downHandler := readServer(t, oidcConfig(down))
	down.server.Close()
	response = postLogout(t, downHandler, "", url.Values{"return_to": {"/products"}})
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "https://ui.example.com/ui/products?logout_error=failed" {
		t.Errorf("issuer out of reach: status %d, Location %q", response.StatusCode, response.Header.Get("Location"))
	}
}

func TestOIDCLogoutNotOffered(t *testing.T) {
	fake := newFakeIdP(t)
	fake.noEndSession = true
	_, h := readServer(t, oidcConfig(fake))
	cookie, csrfToken := oidcSession(t, h)
	response := postLogout(t, h, cookie, url.Values{endpoints.LogoutCSRFField: {csrfToken}})
	if response.StatusCode != http.StatusNotFound {
		t.Errorf("no end_session_endpoint: status %d", response.StatusCode)
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/whoami", Header: withCookie(cookie)}); rec.Code != http.StatusOK {
		t.Errorf("the session ended: status %d", rec.Code)
	}
}

func readBody(t *testing.T, response *http.Response) string {
	t.Helper()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
