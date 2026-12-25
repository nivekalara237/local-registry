package provider

import (
	"encoding/base64"
	"errors"
	"testing"

	"github.com/nivekalara237/local-registry/internal/auth"
)

func schemes(chain auth.Chain) []string {
	var list []string
	for _, authenticator := range chain {
		list = append(list, authenticator.Scheme())
	}
	return list
}

func TestNew(t *testing.T) {
	alice := auth.BasicConfig{Users: []auth.BasicUser{{Username: "alice", Password: base64.StdEncoding.EncodeToString([]byte("pw"))}}}
	cases := map[string]struct {
		cfg         auth.AuthConfig
		wantSchemes []string
	}{
		"no type, no token: read-only": {auth.AuthConfig{}, nil},
		"no type, token":               {auth.AuthConfig{Token: auth.TokenConfig{Value: "t"}}, []string{"Bearer"}},
		"token":                        {auth.AuthConfig{Type: auth.AuthMethodToken, Token: auth.TokenConfig{Value: "t"}}, []string{"Bearer"}},
		"basic":                        {auth.AuthConfig{Type: auth.AuthMethodBasic, Basic: alice}, []string{"Basic"}},
		"basic and token":              {auth.AuthConfig{Type: auth.AuthMethodBasic, Basic: alice, Token: auth.TokenConfig{Value: "t"}}, []string{"Basic", "Bearer"}},
	}
	for name, tc := range cases {
		chain, err := New(tc.cfg)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got := schemes(chain)
		if len(got) != len(tc.wantSchemes) {
			t.Errorf("%s: schemes %q, want %q", name, got, tc.wantSchemes)
			continue
		}
		for i := range got {
			if got[i] != tc.wantSchemes[i] {
				t.Errorf("%s: schemes %q, want %q", name, got, tc.wantSchemes)
			}
		}
	}
}

func TestNewErrors(t *testing.T) {
	for _, method := range []auth.AuthMethod{auth.AuthMethodLDAP, "kerberos"} {
		if _, err := New(auth.AuthConfig{Type: method}); !errors.Is(err, auth.ErrUnsupportedMethod) {
			t.Errorf("%s: err = %v, want ErrUnsupportedMethod", method, err)
		}
	}
	if _, err := New(auth.AuthConfig{Type: auth.AuthMethodBasic}); err == nil {
		t.Error("basic without users: want an error")
	}
	if _, err := New(auth.AuthConfig{Type: auth.AuthMethodOAuth2}); err == nil || errors.Is(err, auth.ErrUnsupportedMethod) {
		t.Errorf("jwt without issuers: err = %v, want a configuration error", err)
	}
	if _, err := New(auth.AuthConfig{Type: auth.AuthMethodOIDC}); err == nil || errors.Is(err, auth.ErrUnsupportedMethod) {
		t.Errorf("oidc without login: err = %v, want a configuration error", err)
	}
}

func TestNewOIDC(t *testing.T) {
	issuers := &auth.OAuth2Config{Issuers: []auth.Issuer{{
		Name: "kc", Issuer: "https://kc.example.com/realms/main", Audience: []string{"local-registry"},
		Login: &auth.OIDCLogin{ClientID: "local-registry", ClientSecret: "s3cret"},
	}}}
	// oidc accepts the issuer's tokens as Bearer, as oauth2 does.
	chain, err := New(auth.AuthConfig{Type: auth.AuthMethodOIDC, OAuth2: issuers, Session: auth.SessionConfig{Enable: true}})
	if err != nil || len(chain) != 1 || chain[0].Scheme() != "Bearer" {
		t.Fatalf("oidc: %v, %q", err, schemes(chain))
	}
	if _, err := New(auth.AuthConfig{Type: auth.AuthMethodOAuth2, OAuth2: issuers}); err == nil {
		t.Error("a login block with auth.type oauth2: want an error")
	}
}
