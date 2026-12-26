package endpoints_test

import (
	"bytes"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/endpoints"
	"github.com/nivekalara237/local-registry/internal/testutil"
)

// TestAuthDebugLog runs logins, reads, writes and a logout under --debug, and checks that the
// debug log tells each step, and never a secret of the client, the person or the session.
func TestAuthDebugLog(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	fake := newFakeIdP(t)
	_, h := readServer(t, oidcConfig(fake))
	var secrets []string

	// Self-login: refused, then accepted.
	selfLogin(t, h, selfLoginURL, `{"username":"alice","password":"alice-wrong"}`)
	cookie, csrfToken := oidcSession(t, h)
	secrets = append(secrets, "alice-pw", "kc-secret", fake.issuedIDToken(), csrfToken, strings.TrimPrefix(cookie, endpoints.SessionCookieName+"="))

	// Reads and writes with the cookie, an unknown cookie, the upload token, a refused JWT.
	otherAudience := fake.signer.Sign(t, map[string]any{"iss": fake.server.URL, "aud": "other", "sub": "u-bob", "exp": time.Now().Add(time.Minute).Unix()})
	calls := []testutil.Call{
		{Method: "GET", Target: "/products", Header: withCookie(cookie)},
		{Method: "PUT", Target: "/gitlab/artifacts/v0.1.0/files/a.bin", Body: "x", Header: withCookie(cookie)},
		{Method: "GET", Target: "/products", Header: withCookie(endpoints.SessionCookieName + "=unknown-session")},
		{Method: "GET", Target: "/whoami", Token: testutil.TestToken},
		{Method: "GET", Target: "/products", Header: map[string]string{"Authorization": "Bearer " + otherAudience}},
		{Method: "GET", Target: "/products", Header: map[string]string{"Authorization": "Digest x"}},
	}
	for _, call := range calls {
		testutil.Do(t, h, call)
	}
	secrets = append(secrets, testutil.TestToken, otherAudience)

	// Redirect login, then logout at the issuer.
	callback, stateCookie := redirectLogin(t, h, "/products")
	parsed, _ := url.Parse(callback)
	secrets = append(secrets, parsed.Query().Get("code"), parsed.Query().Get("state"))
	testutil.Do(t, h, testutil.Call{Method: "GET", Target: callback, Header: withCookie(stateCookie)})
	page := readBody(t, postLogout(t, h, cookie, url.Values{endpoints.LogoutCSRFField: {csrfToken}}))
	logoutState := hiddenFields(page).Get("state")
	secrets = append(secrets, logoutState)
	testutil.Do(t, h, testutil.Call{Method: "GET", Target: "http://localhost/auth/oidc/kc/logout/callback?state=" + url.QueryEscape(logoutState)})

	logs := output.String()
	for _, want := range []string{
		`msg="auth: identity provider call" issuer=kc operation=discovery method=GET`,
		`operation=password_grant method=POST url=` + fake.server.URL + `/token`,
		`status=401`, `body="{\"error\":\"invalid_grant\"`,
		`operation=code_exchange`,
		`msg="auth: oidc self-login attempt" issuer=kc username=alice`,
		`msg="auth: oidc self-login refused" issuer=kc username=alice status=401 reason="issuer refused: invalid_grant"`,
		`msg="auth: oidc self-login done" issuer=kc subject=oauth2:kc:u-alice permissions="[read publish]"`,
		`msg="auth: caller authenticated" via="session cookie" auth_method=oidc subject=oauth2:kc:u-alice`,
		`msg="auth: write with the session cookie refused: X-CSRF-Token token missing"`,
		`msg="auth: session cookie unknown`,
		`msg="auth: caller authenticated" via="authorization header" auth_method=token`,
		`msg="auth: credentials refused" scheme=Bearer status=401`, `bearer=jwt`, `reason="audience mismatch"`,
		`msg="auth: no authenticator for the scheme of the Authorization header" scheme=Digest`,
		`msg="auth: oidc redirect login started" issuer=kc authorization_endpoint=` + fake.server.URL + `/authorize redirect_uri=https://registry.example.com/auth/oidc/kc/callback`,
		`msg="auth: oidc callback received" issuer=kc code_sent=true state_sent=true`,
		`msg="auth: oidc redirect login done" issuer=kc subject=oauth2:kc:u-alice`,
		`msg="auth: oidc logout sent to the issuer" issuer=kc session=true end_session_endpoint=` + fake.server.URL + `/logout id_token_hint=true`,
		`msg="auth: oidc logout callback" issuer=kc state_known=true`,
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("the debug log lacks %q", want)
		}
	}
	// /whoami authenticates twice (protected read, then the route): one line only.
	if count := strings.Count(logs, `via="authorization header" auth_method=token`); count != 1 {
		t.Errorf("the upload token is logged as authenticated %d times, want 1", count)
	}
	for _, secret := range secrets {
		if secret != "" && strings.Contains(logs, secret) {
			t.Errorf("the debug log reveals a secret (%d characters)", len(secret))
		}
	}
	if t.Failed() {
		t.Logf("debug log:\n%s", logs)
	}
}
