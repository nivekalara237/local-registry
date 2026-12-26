package oauth2

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
)

// testAuthenticator trusts two issuers served by provider: corp-sso (discovery, roles and a
// permissions block) and ci (jwks-url, required-claims, no permissions block: read only).
func testAuthenticator(t *testing.T, provider *fakeProvider) *OAuth2Authenticator {
	t.Helper()
	authenticator, err := NewOAuth2Authenticator(&auth.OAuth2Config{Issuers: []auth.Issuer{
		{
			Name: "corp-sso", Issuer: provider.issuer(), Audience: []string{"local-registry"},
			Claims: auth.Claims{Name: "preferred_username", Email: "email", Permissions: "scope", Roles: "realm_access.roles"},
			Permissions: &auth.OAuth2Permissions{
				Read:    &auth.OAuth2Permission{AnyToken: true},
				Publish: &auth.OAuth2Permission{Roles: []string{"lr-publish"}, Permissions: []string{"registry:publish"}},
				Delete:  &auth.OAuth2Permission{Roles: []string{"lr-admin"}},
			},
		},
		{
			Name: "ci", Issuer: "https://token.actions.githubusercontent.com", Audience: []string{"https://registry.example.com"},
			JWKSURL: provider.server.URL + "/keys", Algorithms: []string{"RS256"},
			Claims:         auth.Claims{Name: "repository"},
			RequiredClaims: map[string]string{"repository_owner": "my-org"},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return authenticator
}

// authenticate sends token as Bearer to authenticator.
func authenticate(authenticator *OAuth2Authenticator, header string) (*auth.Principal, error) {
	request := httptest.NewRequest("GET", "/whoami", nil)
	if header != "" {
		request.Header.Set("Authorization", header)
	}
	return authenticator.Authenticate(context.Background(), request)
}

func TestAuthenticateJWT(t *testing.T) {
	provider := newFakeProvider(t)
	provider.setKeys(toJWK(t, "sso-1", keyFor("ES256").Public()), toJWK(t, "ci-1", keyFor("RS256").Public()))
	authenticator := testAuthenticator(t, provider)
	now := time.Now()
	ssoClaims := map[string]any{
		"iss": provider.issuer(), "aud": []string{"account", "local-registry"}, "sub": "f3c1-42",
		"exp": now.Add(5 * time.Minute).Unix(), "iat": now.Unix(),
		"preferred_username": "alice", "email": "alice@example.com", "scope": "openid profile",
		"realm_access": map[string]any{"roles": []string{"lr-publish", "offline_access"}},
	}

	principal, err := authenticate(authenticator, "Bearer "+signToken(t, "ES256", keyFor("ES256"), map[string]any{"kid": "sso-1"}, ssoClaims))
	if err != nil {
		t.Fatalf("corp-sso: %v", err)
	}
	want := auth.Principal{Subject: "oauth2:corp-sso:f3c1-42", Name: "alice", Email: "alice@example.com", Method: auth.AuthMethodOAuth2,
		Permissions: []string{"read", "publish"}, TokenPermissions: []string{"openid", "profile"}, Roles: []string{"lr-publish", "offline_access"}}
	if principal.Subject != want.Subject || principal.Name != want.Name || principal.Email != want.Email ||
		principal.Method != want.Method || !slices.Equal(principal.Permissions, want.Permissions) ||
		!slices.Equal(principal.TokenPermissions, want.TokenPermissions) || !slices.Equal(principal.Roles, want.Roles) || principal.TokenID != "" {
		t.Errorf("principal = %+v\nwant        %+v", *principal, want)
	}

	// The CI issuer: no permissions block, so read only; the name is the repository.
	ciClaims := map[string]any{
		"iss": "https://token.actions.githubusercontent.com", "aud": "https://registry.example.com",
		"sub": "repo:my-org/app:ref:refs/heads/main", "repository": "my-org/app", "repository_owner": "my-org",
		"exp": now.Add(5 * time.Minute).Unix(),
	}
	principal, err = authenticate(authenticator, "bearer "+signToken(t, "RS256", keyFor("RS256"), map[string]any{"kid": "ci-1"}, ciClaims))
	if err != nil {
		t.Fatalf("ci: %v", err)
	}
	if principal.Subject != "oauth2:ci:repo:my-org/app:ref:refs/heads/main" || principal.Name != "my-org/app" ||
		!slices.Equal(principal.Permissions, auth.DefaultPermissions) {
		t.Errorf("ci principal = %+v", *principal)
	}
}

// nullPayloadToken is a compact JWS whose payload is the JSON null, not a claim set.
const nullPayloadToken = "eyJhbGciOiJFUzI1NiIsImtpZCI6InNzby0xIn0.bnVsbA.c2lnbmF0dXJl"

func TestAuthenticateRefusals(t *testing.T) {
	provider := newFakeProvider(t)
	provider.setKeys(toJWK(t, "sso-1", keyFor("ES256").Public()), toJWK(t, "ci-1", keyFor("RS256").Public()))
	authenticator := testAuthenticator(t, provider)
	now := time.Now()
	valid := func(changes map[string]any) map[string]any {
		claims := map[string]any{"iss": provider.issuer(), "aud": "local-registry", "sub": "alice",
			"exp": now.Add(5 * time.Minute).Unix()}
		for name, value := range changes {
			if value == nil {
				delete(claims, name)
			} else {
				claims[name] = value
			}
		}
		return claims
	}
	sso := map[string]any{"kid": "sso-1"}
	otherKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sign := func(algorithm string, header, claims map[string]any) string {
		return "Bearer " + signToken(t, algorithm, keyFor(algorithm), header, claims)
	}
	ciClaims := map[string]any{"iss": "https://token.actions.githubusercontent.com", "aud": "https://registry.example.com",
		"sub": "repo:other/app", "repository_owner": "other", "exp": now.Add(time.Minute).Unix()}

	cases := map[string]struct {
		header string
		reason string // "" for a refusal without Failure
	}{
		"no header":            {"", ""},
		"basic scheme":         {"Basic YTpi", ""},
		"empty bearer":         {"Bearer ", ""},
		"upload token":         {"Bearer " + strings.Repeat("ab", 32), "not a compact JWS"},
		"too large":            {"Bearer " + strings.Repeat("a", auth.DefaultOAuth2MaxSize+1), "larger than max-size"},
		"unknown issuer":       {sign("ES256", sso, valid(map[string]any{"iss": "https://evil.example.com"})), "unknown issuer"},
		"no issuer":            {sign("ES256", sso, valid(map[string]any{"iss": nil})), "unknown issuer"},
		"alg not for issuer":   {sign("ES256", map[string]any{"kid": "ci-1"}, ciClaims), "not allowed for issuer ci"},
		"unknown kid":          {sign("ES256", map[string]any{"kid": "forged"}, valid(nil)), "unknown key id"},
		"signed by other key":  {"Bearer " + signToken(t, "ES256", otherKey, sso, valid(nil)), "bad signature"},
		"expired":              {sign("ES256", sso, valid(map[string]any{"exp": now.Add(-time.Hour).Unix()})), "expired"},
		"no exp":               {sign("ES256", sso, valid(map[string]any{"exp": nil})), "exp is missing"},
		"other audience":       {sign("ES256", sso, valid(map[string]any{"aud": "account"})), "audience mismatch"},
		"required claim":       {sign("RS256", map[string]any{"kid": "ci-1"}, ciClaims), `required claim "repository_owner"`},
		"no subject":           {sign("ES256", sso, valid(map[string]any{"sub": nil})), `subject claim "sub" missing`},
		"alg none in a header": {sign("ES256", map[string]any{"kid": "sso-1", "alg": "none"}, valid(nil)), `"none" not allowed`},
		"payload not object":   {"Bearer " + nullPayloadToken, "malformed payload"},
	}
	for name, tc := range cases {
		principal, err := authenticate(authenticator, tc.header)
		if principal != nil || !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Errorf("%s: principal %v, err %v", name, principal, err)
			continue
		}
		if reason := reasonOf(err); !strings.Contains(reason, tc.reason) || (tc.reason == "" && reason != "") {
			t.Errorf("%s: reason %q, want %q", name, reason, tc.reason)
		}
		// The token never reaches the error.
		if token := strings.TrimPrefix(tc.header, "Bearer "); len(token) > 20 && strings.Contains(err.Error(), token) {
			t.Errorf("%s: the error holds the token", name)
		}
	}
}

func TestAuthenticateClockSkew(t *testing.T) {
	provider := newFakeProvider(t)
	provider.setKeys(toJWK(t, "sso-1", keyFor("ES256").Public()))
	authenticator := testAuthenticator(t, provider)
	issued := time.Now()
	token := "Bearer " + signToken(t, "ES256", keyFor("ES256"), map[string]any{"kid": "sso-1"}, map[string]any{
		"iss": provider.issuer(), "aud": "local-registry", "sub": "alice", "exp": issued.Unix()})
	for offset, wantOK := range map[time.Duration]bool{30 * time.Second: true, 2 * time.Minute: false} {
		authenticator.now = func() time.Time { return issued.Add(offset) }
		if _, err := authenticate(authenticator, token); (err == nil) != wantOK {
			t.Errorf("%v after exp: err = %v", offset, err)
		}
	}
}

func TestGrantedPermissions(t *testing.T) {
	permissions := &auth.OAuth2Permissions{
		Read:          &auth.OAuth2Permission{AnyToken: true},
		Publish:       &auth.OAuth2Permission{Roles: []string{"lr-publishers"}, Permissions: []string{"lr-publish"}},
		UpdateProduct: &auth.OAuth2Permission{Roles: []string{"lr-admins"}},
	}
	cases := map[string]struct {
		tokenPermissions, roles []string
		want                    string
	}{
		"none held":              {nil, nil, "read"},
		"from the permissions":   {[]string{"lr-publish"}, nil, "read,publish"},
		"from the roles":         {nil, []string{"lr-publishers", "lr-admins"}, "read,publish,update-product"},
		"role is not permission": {[]string{"lr-publishers", "lr-admins"}, []string{"lr-publish"}, "read"},
		"delete not given":       {nil, []string{"lr-admins", "delete"}, "read,update-product"},
	}
	for name, tc := range cases {
		if got := strings.Join(grantedPermissions(permissions, tc.tokenPermissions, tc.roles), ","); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	// any-token on a write permission: every valid token may publish.
	if got := grantedPermissions(&auth.OAuth2Permissions{Publish: &auth.OAuth2Permission{AnyToken: true}}, nil, nil); !slices.Equal(got, []string{"publish"}) {
		t.Errorf("any-token publish: %q", got)
	}
	if got := grantedPermissions(nil, nil, nil); !slices.Equal(got, auth.DefaultPermissions) {
		t.Errorf("without permissions: %q", got)
	}
}

// TestPrincipalOfAmbiguousSubject checks that a subject claim with several values is refused:
// the audit log and publishedBy need one caller.
func TestPrincipalOfAmbiguousSubject(t *testing.T) {
	claims, err := decodeClaims([]byte(`{"ids": [{"id": "a"}, {"id": "b"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := principalOf(auth.Issuer{Name: "corp", Claims: auth.Claims{Subject: "ids.id"}}, claims); !strings.Contains(reasonOf(err), "ambiguous") {
		t.Errorf("err = %v, want ambiguous", err)
	}
}

// TestAuthenticatorRunAndUnknownIssuer checks that Run returns when its context ends, and that
// an unknown issuer has no known endpoints.
func TestAuthenticatorRunAndUnknownIssuer(t *testing.T) {
	provider := newFakeProvider(t)
	provider.setKeys(toJWK(t, "sso-1", keyFor("ES256").Public()))
	authenticator := testAuthenticator(t, provider)
	if endpoints := authenticator.KnownLoginEndpoints("absent"); endpoints != (Endpoints{}) {
		t.Errorf("endpoints of an unknown issuer = %+v", endpoints)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() {
		authenticator.Run(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run does not return when its context ends")
	}
}

func TestNewAuthenticatorErrors(t *testing.T) {
	if _, err := NewOAuth2Authenticator(nil); err == nil {
		t.Error("nil: want an error")
	}
	if _, err := NewOAuth2Authenticator(&auth.OAuth2Config{Issuers: []auth.Issuer{{Name: "a"}}}); err == nil {
		t.Error("invalid issuer: want an error")
	}
	_, err := NewOAuth2Authenticator(&auth.OAuth2Config{Issuers: []auth.Issuer{
		{Name: "a", Issuer: "corp", Audience: []string{"lr"}, PublicKeyFile: "/nonexistent/keys.pem"}}})
	if err == nil || !strings.Contains(err.Error(), "public-key-file") {
		t.Errorf("missing key file: %v", err)
	}
}
