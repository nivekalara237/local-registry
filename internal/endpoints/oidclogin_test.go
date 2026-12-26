package endpoints_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/endpoints"
	"github.com/nivekalara237/local-registry/internal/testutil"
	"github.com/nivekalara237/local-registry/internal/testutil/jwttest"
)

const (
	oidcClientID = "local-registry"
	// selfLoginURL is the self-login of issuer kc on the loopback, where plain http is accepted.
	selfLoginURL = "http://localhost/auth/oidc/kc/login"
)

// fakeIdP is an identity provider with discovery, a login page that logs alice in at once (or
// refuses, with deny), and a token endpoint that accepts the codes it handed out (with their
// PKCE verifier) and the password grant of alice (password alice-pw), and signs her ID token.
type fakeIdP struct {
	server *httptest.Server
	signer *jwttest.JWTIssuer
	// down makes the token endpoint answer 503.
	down atomic.Bool
	// deny makes the login page send the browser back with error=access_denied.
	deny atomic.Bool
	// noEndSession leaves end_session_endpoint out of the discovery document (as Dex does).
	noEndSession bool
	// codes are the codes handed out, with the nonce and the PKCE challenge of their login.
	mutex sync.Mutex
	codes map[string][2]string
	// lastIDToken is the last ID token handed out, guarded by mutex.
	lastIDToken string
}

// issuedIDToken returns the last ID token fake handed out.
func (fake *fakeIdP) issuedIDToken() string {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return fake.lastIDToken
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	fake := &fakeIdP{signer: jwttest.NewJWTIssuer(t), codes: map[string][2]string{}}
	aliceToken := func(nonce string) string {
		claims := map[string]any{
			"iss": fake.server.URL, "aud": oidcClientID, "sub": "u-alice", "preferred_username": "alice",
			"groups": []string{"lr-publish"}, "exp": time.Now().Add(5 * time.Minute).Unix(),
		}
		if nonce != "" {
			claims["nonce"] = nonce
		}
		token := fake.signer.Sign(t, claims)
		fake.mutex.Lock()
		fake.lastIDToken = token
		fake.mutex.Unlock()
		return token
	}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/authorize":
			query := r.URL.Query()
			back := url.Values{"state": {query.Get("state")}, "iss": {fake.server.URL}}
			if fake.deny.Load() {
				back.Set("error", "access_denied")
			} else {
				code := "code-" + strconv.Itoa(len(fake.codes)+1)
				fake.mutex.Lock()
				fake.codes[code] = [2]string{query.Get("nonce"), query.Get("code_challenge")}
				fake.mutex.Unlock()
				back.Set("code", code)
			}
			http.Redirect(w, r, query.Get("redirect_uri")+"?"+back.Encode(), http.StatusFound)
		case "/.well-known/openid-configuration":
			document := map[string]string{
				"issuer": fake.server.URL, "jwks_uri": fake.server.URL + "/keys",
				"authorization_endpoint": fake.server.URL + "/authorize", "token_endpoint": fake.server.URL + "/token",
			}
			if !fake.noEndSession {
				document["end_session_endpoint"] = fake.server.URL + "/logout"
			}
			_ = json.NewEncoder(w).Encode(document)
		case "/token":
			if fake.down.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_ = r.ParseForm()
			if r.PostForm.Get("grant_type") == "authorization_code" {
				fake.mutex.Lock()
				issued, found := fake.codes[r.PostForm.Get("code")]
				delete(fake.codes, r.PostForm.Get("code"))
				fake.mutex.Unlock()
				sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
				if !found || base64.RawURLEncoding.EncodeToString(sum[:]) != issued[1] {
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]string{"token_type": "Bearer", "id_token": aliceToken(issued[0])})
				return
			}
			if r.PostForm.Get("username") != "alice" || r.PostForm.Get("password") != "alice-pw" {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": "alice typed alice-wrong"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"token_type": "Bearer", "id_token": aliceToken("")})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

// oidcConfig is auth.type oidc with the issuer kc of fake (self-login on, publish for the
// group lr-publish), login sessions and protected reads.
func oidcConfig(fake *fakeIdP) endpoints.UploadConfig {
	return endpoints.UploadConfig{
		Token:        testutil.TestToken,
		ProtectReads: true,
		PublicURL:    "https://registry.example.com",
		UIURL:        "https://ui.example.com/ui",
		Auth: &auth.AuthConfig{
			Type: auth.AuthMethodOIDC,
			OAuth2: &auth.OAuth2Config{Issuers: []auth.Issuer{{
				Name: "kc", Issuer: fake.server.URL, Audience: []string{oidcClientID}, PublicKeyFile: fake.signer.KeyFile,
				Claims: auth.Claims{Name: "preferred_username", Roles: "groups"},
				Permissions: &auth.OAuth2Permissions{
					Read:    &auth.OAuth2Permission{AnyToken: true},
					Publish: &auth.OAuth2Permission{Roles: []string{"lr-publish"}},
				},
				Login: &auth.OIDCLogin{ClientID: oidcClientID, ClientSecret: "kc-secret", SelfLogin: true},
			}}},
			Session: auth.SessionConfig{Enable: true},
		},
	}
}

// selfLogin posts body to target as JSON.
func selfLogin(t *testing.T, h http.Handler, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: target, Body: body, Header: map[string]string{"Content-Type": "application/json"}})
	return rec
}

func TestOIDCSelfLogin(t *testing.T) {
	fake := newFakeIdP(t)
	auditPath, h := readServer(t, oidcConfig(fake))

	// The login route answers without credentials, although the reads are protected.
	rec := selfLogin(t, h, selfLoginURL, `{"username":"alice","password":"alice-pw"}`)
	var caller endpoints.WhoAmI
	if err := json.Unmarshal(rec.Body.Bytes(), &caller); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("self-login: status %d, body %s", rec.Code, rec.Body)
	}
	if caller.Method != "oidc" || caller.Subject != "oauth2:kc:u-alice" || caller.Name != "alice" ||
		!slices.Equal(caller.Scopes, []string{"read", "publish"}) || len(caller.CSRFToken) != 43 {
		t.Errorf("caller = %+v", caller)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("headers = %v", rec.Header())
	}

	// The cookie reads as any session cookie.
	cookie := sessionCookieOf(t, rec.Result().Cookies())
	if rec, res := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/whoami", Header: withCookie(cookie)}); rec.Code != http.StatusOK || res["method"] != "oidc" {
		t.Fatalf("whoami with the cookie: status %d, body %s", rec.Code, rec.Body)
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/products", Header: withCookie(cookie)}); rec.Code != http.StatusOK {
		t.Fatalf("read with the cookie: status %d", rec.Code)
	}

	events := testutil.ReadAudit(t, auditPath)
	login := events[len(events)-1]
	if login["event"] != "session_login" || login["subject"] != "oauth2:kc:u-alice" || login["method"] != "oidc" || login["issuer"] != "kc" {
		t.Errorf("audit = %v", login)
	}
}

func TestOIDCSelfLoginRefusals(t *testing.T) {
	fake := newFakeIdP(t)
	auditPath, h := readServer(t, oidcConfig(fake))
	jsonHeader := map[string]string{"Content-Type": "application/json"}

	cases := []struct {
		name, target, body string
		header             map[string]string
		status             int
		message            string
	}{
		{"wrong password", selfLoginURL, `{"username":"alice","password":"alice-wrong"}`, jsonHeader, http.StatusUnauthorized, "invalid user name or password"},
		{"empty password", selfLoginURL, `{"username":"alice"}`, jsonHeader, http.StatusUnauthorized, "invalid user name or password"},
		{"unknown issuer", "http://localhost/auth/oidc/other/login", `{"username":"alice","password":"alice-pw"}`, jsonHeader, http.StatusNotFound, "no self-login"},
		{"not JSON", selfLoginURL, "username=alice&password=alice-pw", map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, http.StatusUnsupportedMediaType, "application/json"},
		{"bad JSON", selfLoginURL, `{"username":`, jsonHeader, http.StatusBadRequest, "invalid JSON body"},
		{"plain http to another host", "http://registry.example.com/auth/oidc/kc/login", `{"username":"alice","password":"alice-pw"}`, jsonHeader, http.StatusBadRequest, "sessions need https"},
	}
	for _, tc := range cases {
		rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: tc.target, Body: tc.body, Header: tc.header})
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.message) || rec.Header().Get("Set-Cookie") != "" {
			t.Errorf("%s: status %d, body %s", tc.name, rec.Code, rec.Body)
		}
	}

	// The identity provider is down: 502, the person is not at fault.
	fake.down.Store(true)
	if rec := selfLogin(t, h, selfLoginURL, `{"username":"alice","password":"alice-pw"}`); rec.Code != http.StatusBadGateway {
		t.Errorf("identity provider down: status %d, body %s", rec.Code, rec.Body)
	}

	var refused []map[string]any
	for _, event := range testutil.ReadAudit(t, auditPath) {
		if event["event"] == "session_login_failed" {
			refused = append(refused, event)
		}
		for _, value := range event {
			if text, ok := value.(string); ok && (strings.Contains(text, "alice-wrong") || strings.Contains(text, "alice-pw") || strings.Contains(text, "kc-secret")) {
				t.Errorf("the audit log reveals a secret: %v", event)
			}
		}
	}
	if len(refused) != len(cases)+1 {
		t.Fatalf("%d session_login_failed events, want %d", len(refused), len(cases)+1)
	}
	wrong := refused[0]
	if wrong["reason"] != "issuer refused: invalid_grant" || wrong["username"] != "alice" || wrong["issuer"] != "kc" || wrong["method"] != "oidc" || wrong["status"] != float64(401) {
		t.Errorf("wrong password audit = %v", wrong)
	}
}

func TestOIDCSelfLoginRateLimit(t *testing.T) {
	fake := newFakeIdP(t)
	_, h := readServer(t, oidcConfig(fake))
	for range 5 {
		selfLogin(t, h, selfLoginURL, `{"username":"alice","password":"alice-wrong"}`)
	}
	rec := selfLogin(t, h, selfLoginURL, `{"username":"alice","password":"alice-pw"}`)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "60" {
		t.Fatalf("6th try: status %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	// Another user name counts apart.
	if rec := selfLogin(t, h, selfLoginURL, `{"username":"bob","password":"x"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("another user: status %d, want 401", rec.Code)
	}
}

func TestOIDCSelfLoginOff(t *testing.T) {
	fake := newFakeIdP(t)
	body := `{"username":"alice","password":"alice-pw"}`

	// A login block with the redirection only.
	redirectOnly := oidcConfig(fake)
	redirectOnly.Auth.OAuth2.Issuers[0].Login = &auth.OIDCLogin{ClientID: oidcClientID, ClientSecret: "kc-secret"}
	_, h := readServer(t, redirectOnly)
	if rec := selfLogin(t, h, selfLoginURL, body); rec.Code != http.StatusNotFound {
		t.Errorf("redirection only: status %d, want 404", rec.Code)
	}

	// auth.type oauth2: the tokens of the issuer are accepted, but nobody logs in through it.
	oauth2Only := oidcConfig(fake)
	oauth2Only.Auth.Type = auth.AuthMethodOAuth2
	oauth2Only.Auth.OAuth2.Issuers[0].Login = nil
	_, h = readServer(t, oauth2Only)
	if rec := selfLogin(t, h, selfLoginURL, body); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusNotFound {
		t.Errorf("auth.type oauth2: status %d, want no route", rec.Code)
	}
}

func TestIsOIDCLoginPath(t *testing.T) {
	for path, want := range map[string]bool{
		"/auth/oidc/kc/login": true, "/auth/oidc/kc/login/x": false, "/auth/oidc//login": false,
		"/auth/oidc/kc": false, "/auth/session": false, "/auth/oidc/kc/callback": false, // the callback is a GET: no CORS

	} {
		if got := endpoints.IsOIDCLoginPath(path); got != want {
			t.Errorf("IsOIDCLoginPath(%q) = %v, want %v", path, got, want)
		}
	}
}

// redirectLogin starts a redirect login of issuer kc at h, and plays the login page of fake: it
// returns the callback, as a request to h on the loopback, and the state cookie set at the start.
func redirectLogin(t *testing.T, h http.Handler, returnTo string) (callback, stateCookie string) {
	t.Helper()
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "http://localhost/auth/oidc/kc/login?return_to=" + url.QueryEscape(returnTo)})
	if rec.Code != http.StatusFound {
		t.Fatalf("redirect login: status %d, body %s", rec.Code, rec.Body)
	}
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == endpoints.OIDCStateCookieName {
			stateCookie = cookie.Name + "=" + cookie.Value
		}
	}
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	answer, err := noRedirect.Get(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	_ = answer.Body.Close()
	back, err := url.Parse(answer.Header.Get("Location"))
	if err != nil || back.String() == "" {
		t.Fatalf("login page: status %d, Location %q", answer.StatusCode, answer.Header.Get("Location"))
	}
	return "http://localhost" + back.Path + "?" + back.RawQuery, stateCookie
}

func TestOIDCRedirectLogin(t *testing.T) {
	fake := newFakeIdP(t)
	auditPath, h := readServer(t, oidcConfig(fake))

	rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "http://localhost/auth/oidc/kc/login?return_to=/products/bridge"})
	location, _ := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusFound || !strings.HasPrefix(location.String(), fake.server.URL+"/authorize?") ||
		location.Query().Get("redirect_uri") != "https://registry.example.com/auth/oidc/kc/callback" ||
		rec.Header().Get("Referrer-Policy") != "no-referrer" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("login: status %d, headers %v", rec.Code, rec.Header())
	}
	_, attributes, _ := strings.Cut(rec.Header().Get("Set-Cookie"), ";")
	if want := "Path=/; Max-Age=300; HttpOnly; Secure; SameSite=Lax"; strings.TrimSpace(attributes) != want {
		t.Errorf("state cookie attributes = %q, want %q", strings.TrimSpace(attributes), want)
	}

	callback, stateCookie := redirectLogin(t, h, "/products/bridge?tab=versions")
	rec, _ = testutil.Do(t, h, testutil.Call{Method: "GET", Target: callback, Header: withCookie(stateCookie)})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "https://ui.example.com/ui/products/bridge?tab=versions" {
		t.Fatalf("callback: status %d, Location %q, body %s", rec.Code, rec.Header().Get("Location"), rec.Body)
	}
	if !strings.Contains(strings.Join(rec.Header().Values("Set-Cookie"), "\n"), endpoints.OIDCStateCookieName+"=; Path=/; Max-Age=0") {
		t.Errorf("the state cookie is not cleared: %q", rec.Header().Values("Set-Cookie"))
	}
	cookie := sessionCookieOf(t, rec.Result().Cookies())
	if rec, res := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/whoami", Header: withCookie(cookie)}); rec.Code != http.StatusOK ||
		res["method"] != "oidc" || res["subject"] != "oauth2:kc:u-alice" {
		t.Fatalf("whoami with the cookie: status %d, body %s", rec.Code, rec.Body)
	}

	// The callback serves once.
	rec, _ = testutil.Do(t, h, testutil.Call{Method: "GET", Target: callback, Header: withCookie(stateCookie)})
	if rec.Header().Get("Location") != "https://ui.example.com/ui/?login_error=expired" {
		t.Errorf("callback replayed: Location %q", rec.Header().Get("Location"))
	}

	events := testutil.ReadAudit(t, auditPath)
	var login map[string]any
	for _, event := range events {
		if event["event"] == "session_login" {
			login = event
		}
		for _, value := range event {
			if text, ok := value.(string); ok && (strings.Contains(text, "code-") || strings.Contains(text, "kc-secret")) {
				t.Errorf("the audit log reveals a secret: %v", event)
			}
		}
	}
	if login["method"] != "oidc" || login["issuer"] != "kc" || login["subject"] != "oauth2:kc:u-alice" {
		t.Errorf("session_login = %v", login)
	}
}

func TestOIDCRedirectLoginRefusals(t *testing.T) {
	fake := newFakeIdP(t)
	auditPath, h := readServer(t, oidcConfig(fake))

	location := func(callback, cookie string) string {
		t.Helper()
		call := testutil.Call{Method: "GET", Target: callback}
		if cookie != "" {
			call.Header = withCookie(cookie)
		}
		rec, _ := testutil.Do(t, h, call)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Set-Cookie") == "" {
			t.Fatalf("callback: status %d, body %s", rec.Code, rec.Body)
		}
		for _, cookie := range rec.Result().Cookies() {
			if cookie.Name == endpoints.SessionCookieName {
				t.Fatalf("a refused login opened a session: %s", callback)
			}
		}
		return rec.Header().Get("Location")
	}

	// The state cookie is missing: the login is too old, or comes from another browser.
	callback, _ := redirectLogin(t, h, "/products")
	if got := location(callback, ""); got != "https://ui.example.com/ui/products?login_error=expired" {
		t.Errorf("no state cookie: %q", got)
	}
	// Login CSRF: the callback of another login, with the state cookie of this browser.
	_, stateCookie := redirectLogin(t, h, "/")
	callbackOfAttacker, _ := redirectLogin(t, h, "/")
	if got := location(callbackOfAttacker, stateCookie); got != "https://ui.example.com/ui/?login_error=failed" {
		t.Errorf("state cookie mismatch: %q", got)
	}
	// The person refused at the issuer.
	fake.deny.Store(true)
	callback, stateCookie = redirectLogin(t, h, "/products")
	if got := location(callback, stateCookie); got != "https://ui.example.com/ui/products?login_error=denied" {
		t.Errorf("access denied: %q", got)
	}
	fake.deny.Store(false)
	// The answer of another issuer (RFC 9207).
	callback, stateCookie = redirectLogin(t, h, "/")
	if got := location(strings.Replace(callback, "iss=", "iss=https%3A%2F%2Fevil.example.com&was=", 1), stateCookie); got != "https://ui.example.com/ui/?login_error=failed" {
		t.Errorf("iss of another issuer: %q", got)
	}
	// The issuer is out of reach when the code is traded.
	callback, stateCookie = redirectLogin(t, h, "/")
	fake.down.Store(true)
	if got := location(callback, stateCookie); got != "https://ui.example.com/ui/?login_error=failed" {
		t.Errorf("issuer down: %q", got)
	}
	fake.down.Store(false)

	reasons := map[string]bool{}
	for _, event := range testutil.ReadAudit(t, auditPath) {
		if event["event"] == "session_login_failed" {
			reason, _ := event["reason"].(string)
			reasons[reason] = true
		}
	}
	for _, want := range []string{"no state cookie", "state cookie mismatch", "issuer answered access_denied", "iss parameter mismatch"} {
		if !reasons[want] {
			t.Errorf("no session_login_failed with reason %q in %v", want, reasons)
		}
	}

	// Refused before the issuer: a return_to of another site, an issuer without redirect login.
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "http://localhost/auth/oidc/kc/login?return_to=https://evil.example.com"}); rec.Code != http.StatusBadRequest {
		t.Errorf("return_to of another site: status %d", rec.Code)
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "http://localhost/auth/oidc/other/login"}); rec.Code != http.StatusNotFound {
		t.Errorf("unknown issuer: status %d", rec.Code)
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "http://registry.example.com/auth/oidc/kc/login"}); rec.Code != http.StatusBadRequest {
		t.Errorf("plain http to another host: status %d", rec.Code)
	}
}

// TestOIDCRedirectLoginEdgeCases checks the callbacks refused before the issuer is asked, an
// unknown issuer, an issuer out of reach, too many logins in progress, and a configuration the
// logins cannot run with.
func TestOIDCRedirectLoginEdgeCases(t *testing.T) {
	fake := newFakeIdP(t)
	_, h := readServer(t, oidcConfig(fake))
	location := func(target, cookie string) string {
		t.Helper()
		call := testutil.Call{Method: "GET", Target: target}
		if cookie != "" {
			call.Header = withCookie(cookie)
		}
		rec, _ := testutil.Do(t, h, call)
		return rec.Header().Get("Location")
	}
	if got := location("http://registry.example.com/auth/oidc/kc/callback?state=s&code=c", ""); got != "https://ui.example.com/ui/?login_error=failed" {
		t.Errorf("callback in plain http to another host: %q", got)
	}
	if got := location("http://localhost/auth/oidc/kc/callback?code=c", ""); got != "https://ui.example.com/ui/?login_error=failed" {
		t.Errorf("callback without state: %q", got)
	}
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "http://localhost/auth/oidc/other/callback?state=s&code=c",
		Header: withCookie(endpoints.OIDCStateCookieName + "=s")})
	if rec.Code != http.StatusNotFound {
		t.Errorf("callback of an unknown issuer: status %d", rec.Code)
	}

	// Too many logins in progress: the next one waits.
	for range 1000 {
		testutil.Do(t, h, testutil.Call{Method: "GET", Target: "http://localhost/auth/oidc/kc/login"})
	}
	rec, _ = testutil.Do(t, h, testutil.Call{Method: "GET", Target: "http://localhost/auth/oidc/kc/login"})
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "60" {
		t.Errorf("login beyond the logins in progress: status %d, headers %v", rec.Code, rec.Header())
	}

	// The issuer is out of reach before its discovery document was read.
	down := newFakeIdP(t)
	_, downHandler := readServer(t, oidcConfig(down))
	down.server.Close()
	if rec, _ := testutil.Do(t, downHandler, testutil.Call{Method: "GET", Target: "http://localhost/auth/oidc/kc/login"}); rec.Code != http.StatusBadGateway {
		t.Errorf("issuer out of reach: status %d", rec.Code)
	}

	// A redirect login without public-url nor redirect-url cannot run: no OIDC route at all, the
	// login is an unknown write.
	config := oidcConfig(fake)
	config.PublicURL = ""
	_, noCallback := readServer(t, config)
	if rec := selfLogin(t, noCallback, selfLoginURL, `{"username":"alice","password":"alice-pw"}`); rec.Code == http.StatusOK ||
		len(rec.Result().Cookies()) != 0 {
		t.Errorf("logins without a callback address: status %d, cookies %v", rec.Code, rec.Result().Cookies())
	}
}

func TestOIDCRedirectWithoutUIURL(t *testing.T) {
	fake := newFakeIdP(t)
	cfg := oidcConfig(fake)
	cfg.UIURL = ""
	_, h := readServer(t, cfg)
	callback, stateCookie := redirectLogin(t, h, "/products")
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: callback, Header: withCookie(stateCookie)})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/products" {
		t.Errorf("callback: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestOIDCCapabilities(t *testing.T) {
	fake := newFakeIdP(t)
	cfg := oidcConfig(fake)
	cfg.Auth.OAuth2.Issuers[0].Login.Label = "Keycloak"
	_, h := readServer(t, cfg)

	// /capabilities answers without credentials, although the reads are protected.
	rec, res := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/capabilities"})
	authBlock, _ := res["auth"].(map[string]any)
	logins, _ := authBlock["oidc"].([]any)
	if rec.Code != http.StatusOK || len(logins) != 1 || authBlock["session"] != true {
		t.Fatalf("capabilities: status %d, auth %v", rec.Code, res["auth"])
	}
	want := map[string]any{"name": "kc", "label": "Keycloak", "redirect": true, "selfLogin": true, "login": "/auth/oidc/kc/login"}
	if got := logins[0].(map[string]any); len(got) != len(want) {
		t.Errorf("oidc login = %v, want %v", got, want)
	} else {
		for key, value := range want {
			if got[key] != value {
				t.Errorf("oidc login %s = %v, want %v", key, got[key], value)
			}
		}
	}
	if strings.Contains(rec.Body.String(), "kc-secret") || strings.Contains(rec.Body.String(), oidcClientID) || strings.Contains(rec.Body.String(), fake.server.URL) {
		t.Errorf("capabilities reveal the client or the issuer: %s", rec.Body)
	}
}

// TestOIDCCapabilitiesLogout checks auth.oidc[].logout: announced once the discovery gave an
// end_session_endpoint and the logout callback is known, never otherwise.
func TestOIDCCapabilitiesLogout(t *testing.T) {
	logoutOf := func(h http.Handler) any {
		_, res := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/capabilities"})
		authBlock, _ := res["auth"].(map[string]any)
		logins, _ := authBlock["oidc"].([]any)
		if len(logins) != 1 {
			t.Fatalf("capabilities: auth %v", res["auth"])
		}
		return logins[0].(map[string]any)["logout"]
	}

	fake := newFakeIdP(t)
	_, h := readServer(t, oidcConfig(fake))
	oidcSession(t, h) // the first login reads the discovery document (the server reads it at start)
	if got := logoutOf(h); got != "/auth/oidc/kc/logout" {
		t.Errorf("logout = %v, want /auth/oidc/kc/logout", got)
	}

	// No end_session_endpoint (Dex).
	dex := newFakeIdP(t)
	dex.noEndSession = true
	_, h = readServer(t, oidcConfig(dex))
	oidcSession(t, h)
	if got := logoutOf(h); got != nil {
		t.Errorf("issuer without end_session_endpoint: logout = %v", got)
	}

	// No logout callback: neither public-url nor logout-redirect-url.
	cfg := oidcConfig(newFakeIdP(t))
	cfg.PublicURL = ""
	cfg.Auth.OAuth2.Issuers[0].Login.RedirectURL = "https://registry.example.com/auth/oidc/kc/callback"
	_, h = readServer(t, cfg)
	oidcSession(t, h)
	if got := logoutOf(h); got != nil {
		t.Errorf("no logout callback: logout = %v", got)
	}
}
