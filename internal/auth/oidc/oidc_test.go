package oidc

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/auth/oauth2"
	"github.com/nivekalara237/local-registry/internal/testutil/jwttest"
)

const (
	clientID     = "local-registry"
	clientSecret = "s3cret:with/odd&chars" // escaped by client_secret_basic
	publicURL    = "https://registry.example.com"
)

// fakeIssuer is an identity provider: discovery, and a token endpoint that checks the client,
// the PKCE verifier of the codes it handed out, and the passwords, and signs ID tokens.
type fakeIssuer struct {
	t      *testing.T
	server *httptest.Server
	signer *jwttest.JWTIssuer
	mutex  sync.Mutex
	// codes are the codes the "login page" handed out, with what the token must hold.
	codes map[string]issuedCode
	// tokenStatus, when set, is the status of every token answer (an issuer in trouble).
	tokenStatus int
	// noIDToken makes the token endpoint answer without id_token.
	noIDToken bool
	// lastForm is the form of the last token request.
	lastForm url.Values
	// lastIDToken is the last ID token handed out.
	lastIDToken string
	// noEndSession leaves end_session_endpoint out of the discovery document (as Dex does).
	noEndSession bool
}

type issuedCode struct {
	nonce, challenge, redirectURL string
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	fake := &fakeIssuer{t: t, signer: jwttest.NewJWTIssuer(t), codes: map[string]issuedCode{}}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeIssuer) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		document := map[string]string{
			"issuer": f.server.URL, "jwks_uri": f.server.URL + "/keys",
			"authorization_endpoint": f.server.URL + "/authorize?tenant=main", "token_endpoint": f.server.URL + "/token",
		}
		if !f.noEndSession {
			document["end_session_endpoint"] = f.server.URL + "/logout"
		}
		_ = json.NewEncoder(w).Encode(document)
	case "/token":
		f.token(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeIssuer) token(w http.ResponseWriter, r *http.Request) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	_ = r.ParseForm()
	f.lastForm = r.PostForm
	refuse := func(status int, code string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": "the password of alice is wrong"})
	}
	if f.tokenStatus != 0 {
		w.WriteHeader(f.tokenStatus)
		return
	}
	user, secret, _ := r.BasicAuth()
	user, _ = url.QueryUnescape(user)
	secret, _ = url.QueryUnescape(secret)
	if user != clientID || secret != clientSecret {
		refuse(http.StatusUnauthorized, "invalid_client")
		return
	}
	claims := map[string]any{"iss": f.server.URL, "aud": clientID, "azp": clientID, "exp": time.Now().Add(5 * time.Minute).Unix()}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		issued, found := f.codes[r.PostForm.Get("code")]
		delete(f.codes, r.PostForm.Get("code"))
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !found || base64.RawURLEncoding.EncodeToString(sum[:]) != issued.challenge || r.PostForm.Get("redirect_uri") != issued.redirectURL {
			refuse(http.StatusBadRequest, "invalid_grant")
			return
		}
		claims["sub"], claims["preferred_username"], claims["nonce"] = "u-alice", "alice", issued.nonce
	case "password":
		if r.PostForm.Get("username") != "alice" || r.PostForm.Get("password") != "alice-pw" || !strings.Contains(r.PostForm.Get("scope"), "openid") {
			refuse(http.StatusUnauthorized, "invalid_grant")
			return
		}
		claims["sub"], claims["preferred_username"] = "u-alice", "alice"
	default:
		refuse(http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	answer := map[string]string{"access_token": "opaque", "token_type": "Bearer"}
	if !f.noIDToken {
		answer["id_token"] = f.signer.Sign(f.t, claims)
		f.lastIDToken = answer["id_token"]
	}
	_ = json.NewEncoder(w).Encode(answer)
}

// approve plays the login page: the person logs in, and the issuer redirects the browser back
// with a new code bound to the request it received. nonce replaces the nonce of the request
// when set.
func (f *fakeIssuer) approve(t *testing.T, authorizationURL, nonce string) (code, state string) {
	t.Helper()
	parsed, err := url.Parse(authorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	if nonce == "" {
		nonce = query.Get("nonce")
	}
	code = "code-" + query.Get("state")[:8]
	f.mutex.Lock()
	f.codes[code] = issuedCode{nonce: nonce, challenge: query.Get("code_challenge"), redirectURL: query.Get("redirect_uri")}
	f.mutex.Unlock()
	return code, query.Get("state")
}

// newService serves the login of issuer kc, from fake, with self-login on.
func newService(t *testing.T, fake *fakeIssuer) *Service {
	t.Helper()
	cfg := &auth.OAuth2Config{Issuers: []auth.Issuer{{
		Name: "kc", Issuer: fake.server.URL, Audience: []string{clientID}, PublicKeyFile: fake.signer.KeyFile,
		Claims: auth.Claims{Name: "preferred_username"},
		Login:  &auth.OIDCLogin{ClientID: clientID, ClientSecret: clientSecret, SelfLogin: true},
	}}}
	verifier, err := oauth2.NewOAuth2Authenticator(cfg)
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(cfg, publicURL, verifier)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestRedirectLogin(t *testing.T) {
	fake := newFakeIssuer(t)
	service := newService(t, fake)
	ctx := context.Background()

	authorizationURL, state, err := service.BeginRedirect(ctx, "kc", "/products/bridge?tab=versions")
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(authorizationURL)
	query := parsed.Query()
	for name, want := range map[string]string{
		"tenant": "main", "response_type": "code", "client_id": clientID, "scope": "openid email profile",
		"redirect_uri": publicURL + "/auth/oidc/kc/callback", "code_challenge_method": "S256", "state": state,
	} {
		if got := query.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if !strings.HasPrefix(authorizationURL, fake.server.URL+"/authorize?") || len(query.Get("nonce")) != 43 || len(query.Get("code_challenge")) != 43 {
		t.Errorf("authorization URL = %s", authorizationURL)
	}

	code, state := fake.approve(t, authorizationURL, "")
	identity, returnTo, err := service.FinishRedirect(ctx, "kc", Callback{State: state, Code: code})
	if err != nil {
		t.Fatalf("finish: %v", err)
	}
	principal := identity.Principal
	if identity.IDToken == "" || identity.IDToken != fake.lastIDToken {
		t.Error("the identity must carry the ID token the issuer handed out, for the logout at the issuer")
	}
	if principal.Method != auth.AuthMethodOIDC || principal.Subject != "oauth2:kc:u-alice" || principal.Name != "alice" ||
		returnTo != "/products/bridge?tab=versions" {
		t.Errorf("principal = %+v, returnTo %q", *principal, returnTo)
	}
	if fake.lastForm.Get("code_verifier") == "" || fake.lastForm.Get("client_secret") != "" {
		t.Errorf("token request = %v: want a verifier, and the secret in the Authorization header only", fake.lastForm)
	}

	// A state serves once.
	if _, _, err := service.FinishRedirect(ctx, "kc", Callback{State: state, Code: code}); reasonOf(err) != "state unknown, used or expired" {
		t.Errorf("state used twice: %v", err)
	}
}

func TestRedirectLoginRefusals(t *testing.T) {
	fake := newFakeIssuer(t)
	service := newService(t, fake)
	ctx := context.Background()
	begin := func() string {
		authorizationURL, _, err := service.BeginRedirect(ctx, "kc", "")
		if err != nil {
			t.Fatal(err)
		}
		return authorizationURL
	}

	// The ID token carries the nonce of another login.
	code, state := fake.approve(t, begin(), "nonce-of-another-login")
	if _, returnTo, err := service.FinishRedirect(ctx, "kc", Callback{State: state, Code: code}); !strings.Contains(reasonOf(err), "nonce mismatch") || returnTo != "/" {
		t.Errorf("replayed ID token: %v, returnTo %q", err, returnTo)
	}
	// A code the issuer does not know (or a verifier that does not match).
	_, state = fake.approve(t, begin(), "")
	if _, _, err := service.FinishRedirect(ctx, "kc", Callback{State: state, Code: "forged"}); reasonOf(err) != "issuer refused: invalid_grant" {
		t.Errorf("forged code: %v", err)
	}
	// Too late.
	code, state = fake.approve(t, begin(), "")
	service.pending.now = func() time.Time { return time.Now().Add(PendingTTL) }
	if _, _, err := service.FinishRedirect(ctx, "kc", Callback{State: state, Code: code}); reasonOf(err) != "state unknown, used or expired" {
		t.Errorf("expired state: %v", err)
	}
	service.pending.now = time.Now
	// No such login, an unknown state, a return_to towards another site.
	if _, _, err := service.BeginRedirect(ctx, "absent", ""); !errors.Is(err, ErrNoLogin) {
		t.Errorf("unknown issuer: %v", err)
	}
	if _, _, err := service.FinishRedirect(ctx, "kc", Callback{State: "made-up", Code: "code"}); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("unknown state: %v", err)
	}
	if _, _, err := service.BeginRedirect(ctx, "kc", "https://evil.example.com"); !errors.Is(err, ErrInvalidReturnTo) {
		t.Errorf("return_to of another site: %v", err)
	}
}

func TestSelfLogin(t *testing.T) {
	fake := newFakeIssuer(t)
	service := newService(t, fake)
	ctx := context.Background()

	identity, err := service.SelfLogin(ctx, "kc", "alice", "alice-pw")
	if err != nil || identity.Principal.Method != auth.AuthMethodOIDC || identity.Principal.Subject != "oauth2:kc:u-alice" {
		t.Fatalf("self-login: %+v, %v", identity, err)
	}
	if identity.IDToken == "" || identity.IDToken != fake.lastIDToken {
		t.Error("the identity must carry the ID token the issuer handed out, for the logout at the issuer")
	}
	if fake.lastForm.Get("scope") != "openid email profile" || fake.lastForm.Get("grant_type") != "password" {
		t.Errorf("token request = %v", fake.lastForm)
	}

	// A wrong password is refused credentials; the issuer's description is never kept.
	_, err = service.SelfLogin(ctx, "kc", "alice", "wrong")
	if !errors.Is(err, auth.ErrInvalidCredentials) || reasonOf(err) != "issuer refused: invalid_grant" || strings.Contains(err.Error(), "password of alice") {
		t.Errorf("wrong password: %v", err)
	}
	if _, err := service.SelfLogin(ctx, "kc", "alice", ""); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("empty password: %v", err)
	}
	// An issuer in trouble is not the person's fault.
	fake.tokenStatus = http.StatusBadGateway
	if _, err := service.SelfLogin(ctx, "kc", "alice", "alice-pw"); !errors.Is(err, ErrUnavailable) || errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("issuer down: %v", err)
	}
	fake.tokenStatus = 0
	fake.noIDToken = true
	if _, err := service.SelfLogin(ctx, "kc", "alice", "alice-pw"); !strings.Contains(reasonOf(err), "no id_token") {
		t.Errorf("no id_token: %v", err)
	}
}

func TestLoginModes(t *testing.T) {
	fake := newFakeIssuer(t)
	off := false
	cfg := &auth.OAuth2Config{Issuers: []auth.Issuer{
		{Name: "redirect-only", Issuer: fake.server.URL, Audience: []string{clientID}, PublicKeyFile: fake.signer.KeyFile,
			Login: &auth.OIDCLogin{ClientID: clientID, ClientSecret: clientSecret, Label: "Corp SSO"}},
		{Name: "self-only", Issuer: fake.server.URL + "/other", Audience: []string{clientID}, PublicKeyFile: fake.signer.KeyFile,
			Login: &auth.OIDCLogin{ClientID: clientID, ClientSecret: clientSecret, Redirect: &off, SelfLogin: true}},
		{Name: "bearer-only", Issuer: "https://ci.example.com", Audience: []string{"x"}, PublicKeyFile: fake.signer.KeyFile},
	}}
	verifier, err := oauth2.NewOAuth2Authenticator(cfg)
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(cfg, publicURL, verifier)
	if err != nil {
		t.Fatal(err)
	}
	providers := service.Providers()
	if len(providers) != 2 || providers[0] != (Provider{Name: "redirect-only", Label: "Corp SSO", Redirect: true}) ||
		providers[1] != (Provider{Name: "self-only", Label: "self-only", SelfLogin: true}) {
		t.Errorf("providers = %+v", providers)
	}
	ctx := context.Background()
	if _, err := service.SelfLogin(ctx, "redirect-only", "alice", "alice-pw"); !errors.Is(err, ErrNoLogin) {
		t.Errorf("self-login off: %v", err)
	}
	if _, _, err := service.BeginRedirect(ctx, "self-only", ""); !errors.Is(err, ErrNoLogin) {
		t.Errorf("redirect off: %v", err)
	}
	if _, _, err := service.BeginRedirect(ctx, "bearer-only", ""); !errors.Is(err, ErrNoLogin) {
		t.Errorf("no login block: %v", err)
	}
	// Without public-url nor redirect-url, a redirect login cannot be served.
	if _, err := New(&auth.OAuth2Config{Issuers: cfg.Issuers[:1]}, "", verifier); err == nil {
		t.Error("redirect without callback: want an error")
	}
}

// TestLogoutCallbackURL checks the post_logout_redirect_uri kept for each login: from
// logout-redirect-url, else from public-url; none when unknown, or when public-url does not fit
// (the logout at the issuer is then not offered, the logins still work).
func TestLogoutCallbackURL(t *testing.T) {
	fake := newFakeIssuer(t)
	cases := map[string]struct {
		publicURL, logoutRedirectURL, want string
	}{
		"from public-url":     {publicURL, "", publicURL + "/auth/oidc/kc/logout/callback"},
		"logout-redirect-url": {"", "http://localhost:8077/auth/oidc/kc/logout/callback", "http://localhost:8077/auth/oidc/kc/logout/callback"},
		"none":                {"", "", ""},
		"http public-url":     {"http://registry.example.com", "", ""},
	}
	for name, tc := range cases {
		off := false
		cfg := &auth.OAuth2Config{Issuers: []auth.Issuer{{
			Name: "kc", Issuer: fake.server.URL, Audience: []string{clientID}, PublicKeyFile: fake.signer.KeyFile,
			Login: &auth.OIDCLogin{ClientID: clientID, ClientSecret: clientSecret, Redirect: &off, SelfLogin: true,
				LogoutRedirectURL: tc.logoutRedirectURL},
		}}}
		verifier, err := oauth2.NewOAuth2Authenticator(cfg)
		if err != nil {
			t.Fatal(err)
		}
		service, err := New(cfg, tc.publicURL, verifier)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := service.logins["kc"].logoutCallbackURL; got != tc.want {
			t.Errorf("%s: logout callback = %q, want %q", name, got, tc.want)
		}
	}
}

func TestLogout(t *testing.T) {
	fake := newFakeIssuer(t)
	service := newService(t, fake)
	ctx := context.Background()

	logout, err := service.BeginLogout(ctx, "kc", "/products/bridge", "the.id.token")
	if err != nil {
		t.Fatal(err)
	}
	parameters := logout.Parameters
	if logout.EndSession != fake.server.URL+"/logout" || parameters.Get("client_id") != clientID ||
		parameters.Get("post_logout_redirect_uri") != publicURL+"/auth/oidc/kc/logout/callback" ||
		parameters.Get("id_token_hint") != "the.id.token" || len(parameters.Get("state")) != 43 {
		t.Errorf("logout = %+v", logout)
	}
	state := parameters.Get("state")
	// A logout state cannot end a login.
	if _, _, err := service.FinishRedirect(ctx, "kc", Callback{State: state, Code: "code"}); reasonOf(err) != "state of a logout" {
		t.Errorf("login callback with a logout state: %v", err)
	}

	logout, _ = service.BeginLogout(ctx, "kc", "/products/bridge", "")
	if logout.Parameters.Has("id_token_hint") {
		t.Error("id_token_hint sent without an ID token")
	}
	state = logout.Parameters.Get("state")
	if returnTo, err := service.FinishLogout("kc", state); err != nil || returnTo != "/products/bridge" {
		t.Errorf("finish logout = %q, %v", returnTo, err)
	}
	// A state serves once; an unknown state or a login state goes to the root.
	if returnTo, _ := service.FinishLogout("kc", state); returnTo != "/" {
		t.Errorf("state used twice: %q", returnTo)
	}
	_, loginState, _ := service.BeginRedirect(ctx, "kc", "/secret")
	if returnTo, _ := service.FinishLogout("kc", loginState); returnTo != "/" {
		t.Errorf("logout callback with a login state: %q", returnTo)
	}
	if _, err := service.FinishLogout("absent", state); !errors.Is(err, ErrNoLogin) {
		t.Errorf("unknown issuer: %v", err)
	}

	if _, err := service.BeginLogout(ctx, "absent", "/", ""); !errors.Is(err, ErrNoLogin) {
		t.Errorf("unknown issuer: %v", err)
	}
	if _, err := service.BeginLogout(ctx, "kc", "//evil.example.com", ""); !errors.Is(err, ErrInvalidReturnTo) {
		t.Errorf("open redirect: %v", err)
	}
}

// TestLogoutOffered checks that Run reads the discovery document at start, so that
// LogoutOffered knows the end_session_endpoint before any login, without waiting for it.
func TestLogoutOffered(t *testing.T) {
	fake := newFakeIssuer(t)
	service := newService(t, fake)
	if service.LogoutOffered("kc") || service.LogoutOffered("absent") {
		t.Fatal("logout offered before the discovery")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go service.Run(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for !service.LogoutOffered("kc") {
		if time.Now().After(deadline) {
			t.Fatal("Run did not read the discovery document")
		}
		time.Sleep(10 * time.Millisecond)
	}

	dex := newFakeIssuer(t)
	dex.noEndSession = true
	service = newService(t, dex)
	if _, err := service.SelfLogin(ctx, "kc", "alice", "alice-pw"); err != nil {
		t.Fatal(err)
	}
	if service.LogoutOffered("kc") {
		t.Error("logout offered without end_session_endpoint")
	}
}

func TestLogoutNotOffered(t *testing.T) {
	ctx := context.Background()
	// No end_session_endpoint (Dex).
	fake := newFakeIssuer(t)
	fake.noEndSession = true
	if _, err := newService(t, fake).BeginLogout(ctx, "kc", "/", ""); !errors.Is(err, ErrNoLogout) {
		t.Errorf("no end_session_endpoint: %v", err)
	}

	// No post_logout_redirect_uri: neither public-url nor logout-redirect-url.
	fake = newFakeIssuer(t)
	off := false
	cfg := &auth.OAuth2Config{Issuers: []auth.Issuer{{
		Name: "kc", Issuer: fake.server.URL, Audience: []string{clientID}, PublicKeyFile: fake.signer.KeyFile,
		Login: &auth.OIDCLogin{ClientID: clientID, ClientSecret: clientSecret, Redirect: &off, SelfLogin: true},
	}}}
	verifier, err := oauth2.NewOAuth2Authenticator(cfg)
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(cfg, "", verifier)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.BeginLogout(ctx, "kc", "/", ""); !errors.Is(err, ErrNoLogout) || service.LogoutCallbackURL("kc") != "" {
		t.Errorf("no logout callback: %v", err)
	}
}

func TestPendingStore(t *testing.T) {
	store := newPendingStore()
	for range maxPending {
		if _, kept := store.add(pendingLogin{issuer: "kc"}); !kept {
			t.Fatal("refused before maxPending")
		}
	}
	if _, kept := store.add(pendingLogin{issuer: "kc"}); kept {
		t.Error("kept beyond maxPending")
	}
	// Expired logins make room again.
	store.now = func() time.Time { return time.Now().Add(PendingTTL) }
	if _, kept := store.add(pendingLogin{issuer: "kc"}); !kept || store.len() != 1 {
		t.Errorf("after expiry: kept %v, %d logins", kept, store.len())
	}
}

func TestCleanReturnTo(t *testing.T) {
	for returnTo, want := range map[string]string{"": "/", "/": "/", "/products/bridge?tab=v#top": "/products/bridge?tab=v#top"} {
		if got, err := CleanReturnTo(returnTo); err != nil || got != want {
			t.Errorf("%q: %q, %v", returnTo, got, err)
		}
	}
	for _, returnTo := range []string{"//evil.example.com", "/\\evil.example.com", "https://evil.example.com/", "products",
		"javascript:alert(1)", "/a\nb", "/" + strings.Repeat("a", maxReturnTo), "/%zz"} {
		if _, err := CleanReturnTo(returnTo); !errors.Is(err, ErrInvalidReturnTo) {
			t.Errorf("%q: err = %v", returnTo, err)
		}
	}
}

func TestBasicCredentialsAndErrorCodes(t *testing.T) {
	header := basicCredentials(credentials{clientID: "a:b", clientSecret: "c d"})
	decoded, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(header, "Basic "))
	if string(decoded) != "a%3Ab:c+d" {
		t.Errorf("client_secret_basic = %q", decoded)
	}
	for code, want := range map[string]string{"invalid_grant": "invalid_grant", "<script>x": "scriptx", "": "unknown",
		strings.Repeat("a", 60): strings.Repeat("a", 40)} {
		if got := errorCode(code); got != want {
			t.Errorf("errorCode(%q) = %q, want %q", code, got, want)
		}
	}
}

// TestTokenEndpointUnavailable checks the answers of a token endpoint that is not one: they
// are ErrUnavailable (502 for the person), never a refusal of the person.
func TestTokenEndpointUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect": // never followed: it would send the code or the password elsewhere
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		case "/truncated": // announces more than it sends
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte(`{"id_token":`))
		case "/large":
			_, _ = w.Write([]byte(strings.Repeat(" ", maxTokenAnswerSize+1)))
		case "/elsewhere":
			t.Error("the token client followed a redirect")
		}
	}))
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	client := newTokenClient()
	for name, endpoint := range map[string]string{
		"redirect":         server.URL + "/redirect",
		"truncated answer": server.URL + "/truncated",
		"answer too large": server.URL + "/large",
		"unreachable":      closed.URL + "/token",
		"invalid address":  "http://bad host/token",
	} {
		_, err := client.passwordGrant(context.Background(), endpoint, credentials{clientID: clientID}, "alice", "pw", []string{"openid"})
		if !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: err = %v, want ErrUnavailable", name, err)
		}
	}
	server.Close()
}

// stubVerifier answers the endpoints and the ID token checks of a test: an error when set.
type stubVerifier struct {
	endpoints      oauth2.Endpoints
	endpointsError error
	verifyError    error
}

func (stub stubVerifier) VerifyIDToken(context.Context, string, string, string) (*auth.Principal, error) {
	return nil, stub.verifyError
}

func (stub stubVerifier) LoginEndpoints(context.Context, string) (oauth2.Endpoints, error) {
	return stub.endpoints, stub.endpointsError
}

func (stub stubVerifier) KnownLoginEndpoints(string) oauth2.Endpoints { return stub.endpoints }

// stubService is a service of the issuer kc (redirect and self-login, logout callback) that
// asks stub for the endpoints and the ID token checks.
func stubService(t *testing.T, stub stubVerifier) *Service {
	t.Helper()
	cfg := &auth.OAuth2Config{Issuers: []auth.Issuer{{
		Name: "kc", Issuer: "https://sso.example.com", Audience: []string{clientID},
		Login: &auth.OIDCLogin{ClientID: clientID, ClientSecret: clientSecret, SelfLogin: true},
	}}}
	service, err := New(cfg, publicURL, stub)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

// TestServiceFailures checks the logins and logouts that cannot go on: no login configured,
// an issuer out of reach, an invalid authorization endpoint, too many logins in progress, a
// state of another issuer, a callback without code, an ID token refused.
func TestServiceFailures(t *testing.T) {
	ctx := context.Background()
	if _, err := New(&auth.OAuth2Config{Issuers: []auth.Issuer{{Name: "kc"}}}, publicURL, stubVerifier{}); err == nil {
		t.Error("New without any login block: want an error")
	}

	down := stubService(t, stubVerifier{endpointsError: errors.New("connection refused")})
	if _, _, err := down.BeginRedirect(ctx, "kc", "/"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("BeginRedirect, issuer down: %v", err)
	}
	if _, err := down.SelfLogin(ctx, "kc", "alice", "pw"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("SelfLogin, issuer down: %v", err)
	}
	if _, err := down.BeginLogout(ctx, "kc", "/", ""); !errors.Is(err, ErrUnavailable) {
		t.Errorf("BeginLogout, issuer down: %v", err)
	}
	state, _ := down.pending.add(pendingLogin{issuer: "kc"})
	if _, _, err := down.FinishRedirect(ctx, "kc", Callback{State: state, Code: "c"}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("FinishRedirect, issuer down: %v", err)
	}

	badAddress := stubService(t, stubVerifier{endpoints: oauth2.Endpoints{Authorization: "http://[::1", Token: "https://sso.example.com/token"}})
	if _, _, err := badAddress.BeginRedirect(ctx, "kc", "/"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("BeginRedirect, invalid authorization endpoint: %v", err)
	}

	endpoints := oauth2.Endpoints{Authorization: "https://sso.example.com/auth", Token: "https://sso.example.com/token", EndSession: "https://sso.example.com/logout"}
	busy := stubService(t, stubVerifier{endpoints: endpoints})
	for range maxPending {
		busy.pending.add(pendingLogin{issuer: "kc"})
	}
	if _, _, err := busy.BeginRedirect(ctx, "kc", "/"); !errors.Is(err, ErrBusy) {
		t.Errorf("BeginRedirect, too many logins: %v", err)
	}
	if _, err := busy.BeginLogout(ctx, "kc", "/", ""); !errors.Is(err, ErrBusy) {
		t.Errorf("BeginLogout, too many logins: %v", err)
	}

	service := stubService(t, stubVerifier{endpoints: endpoints})
	if _, _, err := service.FinishRedirect(ctx, "absent", Callback{}); !errors.Is(err, ErrNoLogin) {
		t.Errorf("FinishRedirect, unknown issuer: %v", err)
	}
	other, _ := service.pending.add(pendingLogin{issuer: "other"})
	if _, _, err := service.FinishRedirect(ctx, "kc", Callback{State: other, Code: "c"}); reasonOf(err) != "state of another issuer" {
		t.Errorf("FinishRedirect, state of another issuer: %v", err)
	}
	noCode, _ := service.pending.add(pendingLogin{issuer: "kc"})
	if _, _, err := service.FinishRedirect(ctx, "kc", Callback{State: noCode}); reasonOf(err) != "no code" {
		t.Errorf("FinishRedirect, no code: %v", err)
	}

	fake := newFakeIssuer(t)
	refusing := stubService(t, stubVerifier{endpoints: oauth2.Endpoints{Token: fake.server.URL + "/token"}, verifyError: errors.New("bad signature")})
	if _, err := refusing.SelfLogin(ctx, "kc", "alice", "alice-pw"); err == nil || err.Error() != "bad signature" {
		t.Errorf("SelfLogin, ID token refused: %v", err)
	}
}

func reasonOf(err error) string {
	var failure *Failure
	if errors.As(err, &failure) {
		return failure.Reason
	}
	var tokenFailure *oauth2.Failure
	if errors.As(err, &tokenFailure) {
		return tokenFailure.Reason
	}
	return ""
}

func TestRedirectCallbackParameters(t *testing.T) {
	fake := newFakeIssuer(t)
	service := newService(t, fake)
	ctx := context.Background()
	begin := func() (string, string) {
		authorizationURL, _, err := service.BeginRedirect(ctx, "kc", "/products")
		if err != nil {
			t.Fatal(err)
		}
		return fake.approve(t, authorizationURL, "")
	}

	// RFC 9207: an iss parameter that names the issuer is accepted, another one refused.
	code, state := begin()
	if _, _, err := service.FinishRedirect(ctx, "kc", Callback{State: state, Code: code, Issuer: fake.server.URL}); err != nil {
		t.Errorf("iss of the issuer: %v", err)
	}
	code, state = begin()
	_, returnTo, err := service.FinishRedirect(ctx, "kc", Callback{State: state, Code: code, Issuer: "https://evil.example.com"})
	if reasonOf(err) != "iss parameter mismatch" || LoginErrorOf(err) != LoginFailed || returnTo != "/products" {
		t.Errorf("iss of another issuer: %v, returnTo %q", err, returnTo)
	}

	// The person refused at the issuer, or the issuer failed.
	_, state = begin()
	if _, _, err := service.FinishRedirect(ctx, "kc", Callback{State: state, Error: "access_denied"}); LoginErrorOf(err) != LoginDenied {
		t.Errorf("access_denied: %v", err)
	}
	_, state = begin()
	if _, _, err := service.FinishRedirect(ctx, "kc", Callback{State: state, Error: "server_error<script>"}); reasonOf(err) != "issuer answered server_errorscript" {
		t.Errorf("server_error: %v", err)
	}
	if _, _, err := service.FinishRedirect(ctx, "kc", Callback{State: "made-up", Code: "x"}); LoginErrorOf(err) != LoginExpired {
		t.Errorf("unknown state: %v", err)
	}

	// A cancelled login cannot end anymore.
	code, state = begin()
	if returnTo := service.CancelRedirect(state); returnTo != "/products" {
		t.Errorf("CancelRedirect = %q", returnTo)
	}
	if _, _, err := service.FinishRedirect(ctx, "kc", Callback{State: state, Code: code}); LoginErrorOf(err) != LoginExpired {
		t.Errorf("cancelled login: %v", err)
	}
	if returnTo := service.CancelRedirect("made-up"); returnTo != "/" {
		t.Errorf("CancelRedirect of an unknown state = %q", returnTo)
	}
	if LoginErrorOf(ErrUnavailable) != LoginFailed {
		t.Error("an issuer out of reach is a failed login")
	}
}
