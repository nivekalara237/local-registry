package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/nivekalara237/local-registry/internal/auth"
	"go.yaml.in/yaml/v3"
)

// fakeAuthenticator accepts any credentials of its scheme and names the caller after it.
type fakeAuthenticator struct{ scheme string }

func (f fakeAuthenticator) Scheme() string    { return f.scheme }
func (f fakeAuthenticator) Challenge() string { return f.scheme + ` realm="test"` }
func (f fakeAuthenticator) Authenticate(context.Context, *http.Request) (*auth.Principal, error) {
	return &auth.Principal{Name: f.scheme}, nil
}

func requestWith(authorization string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	return req
}

func TestChainPicksTheAuthenticatorOfTheScheme(t *testing.T) {
	chain := auth.Chain{fakeAuthenticator{"Basic"}, fakeAuthenticator{"Bearer"}}
	for header, want := range map[string]string{"Basic abc": "Basic", "bearer xyz": "Bearer"} {
		principal, err := chain.Authenticate(context.Background(), requestWith(header))
		if err != nil || principal.Name != want {
			t.Errorf("%q: got %v, %v; want %s", header, principal, err, want)
		}
	}
}

func TestChainRefusals(t *testing.T) {
	chain := auth.Chain{fakeAuthenticator{"Basic"}}
	if _, err := chain.Authenticate(context.Background(), requestWith("")); !errors.Is(err, auth.ErrMissingCredentials) {
		t.Errorf("no header: err = %v, want ErrMissingCredentials", err)
	}
	if _, err := chain.Authenticate(context.Background(), requestWith("Bearer xyz")); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("scheme not accepted: err = %v, want ErrInvalidCredentials", err)
	}
	if !chain.Enabled() || (auth.Chain{}).Enabled() {
		t.Error("Enabled: want true with an authenticator, false without")
	}
	if got := chain.Challenges(); !slices.Equal(got, []string{`Basic realm="test"`}) {
		t.Errorf("Challenges = %q", got)
	}
}

func TestMiddleware(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := auth.PrincipalFromContext(r.Context())
		if !ok {
			t.Error("no principal in the context")
			return
		}
		_, _ = w.Write([]byte(principal.Name))
	})
	cases := []struct {
		chain      auth.Chain
		header     string
		wantStatus int
	}{
		{auth.Chain{}, "Basic abc", http.StatusForbidden},
		{auth.Chain{fakeAuthenticator{"Basic"}, fakeAuthenticator{"Bearer"}}, "", http.StatusUnauthorized},
		{auth.Chain{fakeAuthenticator{"Basic"}}, "Basic abc", http.StatusOK},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		auth.AuthenticationMiddleware(tc.chain)(next).ServeHTTP(rec, requestWith(tc.header))
		if rec.Code != tc.wantStatus {
			t.Errorf("header %q: status %d, want %d", tc.header, rec.Code, tc.wantStatus)
		}
		if rec.Code == http.StatusUnauthorized && len(rec.Header().Values("WWW-Authenticate")) != len(tc.chain) {
			t.Errorf("challenges = %q, want one per scheme", rec.Header().Values("WWW-Authenticate"))
		}
	}
}

func TestScopesAcceptAListOrAString(t *testing.T) {
	want := auth.Scopes{"read", "publish", "delete"}
	for _, doc := range []string{"scopes: read,publish, delete", "scopes: [read, ' publish', delete, '']"} {
		var user auth.BasicUser
		if err := yaml.Unmarshal([]byte(doc), &user); err != nil || !slices.Equal(user.Scopes, want) {
			t.Errorf("yaml %q: %q, %v", doc, user.Scopes, err)
		}
	}
	for _, doc := range []string{`{"scopes":"read,publish, delete"}`, `{"scopes":["read","publish","delete"]}`} {
		var user auth.BasicUser
		if err := json.Unmarshal([]byte(doc), &user); err != nil || !slices.Equal(user.Scopes, want) {
			t.Errorf("json %q: %q, %v", doc, user.Scopes, err)
		}
	}
	var user auth.BasicUser
	if err := yaml.Unmarshal([]byte("scopes: {read: true}"), &user); err == nil {
		t.Error("a map of scopes: want an error")
	}
}
