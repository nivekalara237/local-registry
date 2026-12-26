package oauth2

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
)

// loginAuthenticator trusts two issuers served by provider: kc, with a login for the client
// local-registry, and other, without login.
func loginAuthenticator(t *testing.T, provider *fakeProvider) *OAuth2Authenticator {
	t.Helper()
	authenticator, err := NewOAuth2Authenticator(&auth.OAuth2Config{Issuers: []auth.Issuer{
		{
			Name: "kc", Issuer: provider.issuer(), Audience: []string{"local-registry", "account"},
			Claims:         auth.Claims{Name: "preferred_username", Email: "email", Roles: "realm_access.roles"},
			Permissions:    &auth.OAuth2Permissions{Read: &auth.OAuth2Permission{AnyToken: true}, Publish: &auth.OAuth2Permission{Roles: []string{"lr-publishers"}}},
			RequiredClaims: map[string]string{"email_verified": "true"},
			Login:          &auth.OIDCLogin{ClientID: "local-registry", ClientSecret: "s3cret"},
		},
		{Name: "other", Issuer: "https://other.example.com", Audience: []string{"local-registry"}, JWKSURL: provider.server.URL + "/keys"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return authenticator
}

func TestVerifyIDToken(t *testing.T) {
	provider := newFakeProvider(t)
	provider.setKeys(toJWK(t, "k1", keyFor("ES256").Public()))
	authenticator := loginAuthenticator(t, provider)
	ctx := context.Background()
	idToken := func(changes map[string]any) string {
		claims := map[string]any{
			"iss": provider.issuer(), "aud": "local-registry", "azp": "local-registry", "sub": "u-1",
			"exp": time.Now().Add(5 * time.Minute).Unix(), "iat": time.Now().Unix(), "nonce": "n-123",
			"preferred_username": "alice", "email": "alice@example.org", "email_verified": true,
			"realm_access": map[string]any{"roles": []string{"lr-publishers"}},
		}
		for name, value := range changes {
			if value == nil {
				delete(claims, name)
			} else {
				claims[name] = value
			}
		}
		return signToken(t, "ES256", keyFor("ES256"), map[string]any{"kid": "k1"}, claims)
	}

	principal, err := authenticator.VerifyIDToken(ctx, "kc", idToken(nil), "n-123")
	if err != nil {
		t.Fatalf("valid ID token: %v", err)
	}
	if principal.Method != auth.AuthMethodOIDC || principal.Subject != "oauth2:kc:u-1" || principal.Name != "alice" ||
		principal.Email != "alice@example.org" || strings.Join(principal.Permissions, ",") != "read,publish" || !principal.ExpiresAt.IsZero() {
		t.Errorf("principal = %+v", *principal)
	}
	// A self-login (password grant) checks no nonce.
	if _, err := authenticator.VerifyIDToken(ctx, "kc", idToken(map[string]any{"nonce": nil}), ""); err != nil {
		t.Errorf("without nonce, none expected: %v", err)
	}
	// Several audiences are fine with azp naming the client.
	if _, err := authenticator.VerifyIDToken(ctx, "kc", idToken(map[string]any{"aud": []string{"local-registry", "account"}}), "n-123"); err != nil {
		t.Errorf("several audiences with azp: %v", err)
	}

	refused := map[string]struct {
		token, nonce, reason string
	}{
		"wrong nonce":           {idToken(nil), "n-other", "nonce mismatch"},
		"nonce missing":         {idToken(map[string]any{"nonce": nil}), "n-123", "nonce mismatch"},
		"other client":          {idToken(map[string]any{"aud": "account", "azp": nil}), "n-123", "audience mismatch"},
		"azp of another client": {idToken(map[string]any{"azp": "account"}), "n-123", "authorized party mismatch"},
		"several aud, no azp":   {idToken(map[string]any{"aud": []string{"local-registry", "account"}, "azp": nil}), "n-123", "several audiences without azp"},
		"another issuer":        {idToken(map[string]any{"iss": "https://other.example.com"}), "n-123", "issuer mismatch"},
		"expired":               {idToken(map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}), "n-123", "expired"},
		"required claim":        {idToken(map[string]any{"email_verified": false}), "n-123", "required claim"},
		"not a JWS":             {"abc", "n-123", "malformed"},
		"too large":             {strings.Repeat("a", auth.DefaultOAuth2MaxSize+1), "n-123", "larger than max-size"},
		"payload not object":    {nullPayloadToken, "n-123", "malformed payload"},
		"no subject":            {idToken(map[string]any{"sub": nil}), "n-123", `subject claim "sub" missing`},
		"signed by another key": {signToken(t, "ES256", keyFor("ES384"), map[string]any{"kid": "k1"}, map[string]any{"iss": provider.issuer()}), "", "bad signature"},
	}
	for name, tc := range refused {
		if _, err := authenticator.VerifyIDToken(ctx, "kc", tc.token, tc.nonce); !strings.Contains(reasonOf(err), tc.reason) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.reason)
		}
	}
	for _, name := range []string{"other", "absent"} {
		if _, err := authenticator.VerifyIDToken(ctx, name, idToken(nil), "n-123"); err == nil {
			t.Errorf("issuer %s: want an error", name)
		}
	}
}

func TestLoginEndpoints(t *testing.T) {
	provider := newFakeProvider(t)
	provider.setKeys(toJWK(t, "k1", keyFor("ES256").Public()))
	authenticator := loginAuthenticator(t, provider)
	ctx := context.Background()

	// Without a discovery yet, the document is read on demand.
	endpoints, err := authenticator.LoginEndpoints(ctx, "kc")
	if err != nil || endpoints.Authorization != provider.server.URL+"/authorize" || endpoints.Token != provider.server.URL+"/token" {
		t.Fatalf("endpoints = %+v, %v", endpoints, err)
	}
	// Without end_session_endpoint (Dex), the issuer offers no logout.
	if endpoints.EndSession != "" {
		t.Errorf("end session = %q, want none", endpoints.EndSession)
	}
	before := provider.requests.Load()
	if _, err := authenticator.LoginEndpoints(ctx, "kc"); err != nil || provider.requests.Load() != before {
		t.Errorf("kept endpoints: %v, %d requests", err, provider.requests.Load()-before)
	}
	if _, err := authenticator.LoginEndpoints(ctx, "absent"); err == nil {
		t.Error("unknown issuer: want an error")
	}
}

// TestEndSessionEndpoint checks that end_session_endpoint is kept when it is https (or http
// towards the loopback), and ignored otherwise, without failing the logins.
func TestEndSessionEndpoint(t *testing.T) {
	cases := map[string]struct {
		endSession func(provider *fakeProvider) string
		want       func(provider *fakeProvider) string
	}{
		"loopback": {
			func(p *fakeProvider) string { return p.server.URL + "/logout" },
			func(p *fakeProvider) string { return p.server.URL + "/logout" },
		},
		"https":             {func(*fakeProvider) string { return "https://idp.example.com/logout" }, func(*fakeProvider) string { return "https://idp.example.com/logout" }},
		"http not loopback": {func(*fakeProvider) string { return "http://idp.example.com/logout" }, func(*fakeProvider) string { return "" }},
		"not absolute":      {func(*fakeProvider) string { return "/logout" }, func(*fakeProvider) string { return "" }},
	}
	for name, tc := range cases {
		provider := newFakeProvider(t)
		provider.setKeys(toJWK(t, "k1", keyFor("ES256").Public()))
		provider.endSession = tc.endSession(provider)
		endpoints, err := loginAuthenticator(t, provider).LoginEndpoints(context.Background(), "kc")
		if err != nil || endpoints.Token == "" {
			t.Errorf("%s: the logins must still work: %+v, %v", name, endpoints, err)
			continue
		}
		if want := tc.want(provider); endpoints.EndSession != want {
			t.Errorf("%s: end session = %q, want %q", name, endpoints.EndSession, want)
		}
	}
}

func TestLoginEndpointsUnavailable(t *testing.T) {
	provider := newFakeProvider(t)
	provider.setKeys(toJWK(t, "k1", keyFor("ES256").Public()))
	provider.down.Store(true)
	clock := time.Unix(1_800_000_000, 0)
	keys := keysOf(t, provider, &clock)
	ctx := context.Background()

	if _, err := keys.loginEndpoints(ctx); err == nil {
		t.Fatal("provider down: want an error")
	}
	// Retried at most once a minute.
	before := provider.requests.Load()
	_, _ = keys.loginEndpoints(ctx)
	if provider.requests.Load() != before {
		t.Error("the discovery was read again within a minute")
	}
	provider.down.Store(false)
	clock = clock.Add(forcedRefreshInterval)
	if endpoints, err := keys.loginEndpoints(ctx); err != nil || endpoints.Token == "" {
		t.Errorf("back up: %+v, %v", endpoints, err)
	}

	// A discovery of the keys keeps the endpoints too.
	fresh := keysOf(t, provider, &clock)
	if err := fresh.fetch(ctx); err != nil {
		t.Fatal(err)
	}
	if fresh.knownEndpoints().Authorization == "" {
		t.Error("the discovery of the keys did not keep the endpoints")
	}
}
