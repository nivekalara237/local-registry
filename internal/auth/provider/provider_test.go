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
	for _, method := range []auth.AuthMethod{auth.AuthMethodOIDC, auth.AuthMethodLDAP, "kerberos"} {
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
}
