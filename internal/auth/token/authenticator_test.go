package token

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nivekalara237/local-registry/internal/audit"
	"github.com/nivekalara237/local-registry/internal/auth"
)

func TestAuthenticate(t *testing.T) {
	const uploadToken = "0123456789abcdef"
	authenticator, err := NewTokenAuth(auth.TokenConfig{Value: uploadToken})
	if err != nil {
		t.Fatal(err)
	}
	request := func(authorization string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		return req
	}

	for _, header := range []string{"Bearer " + uploadToken, "bearer " + uploadToken} {
		principal, err := authenticator.Authenticate(context.Background(), request(header))
		if err != nil {
			t.Fatalf("%q: %v", header, err)
		}
		tokenID := audit.TokenID(uploadToken)
		if principal.TokenID != tokenID || principal.Subject != "token:"+tokenID || principal.Method != auth.AuthMethodToken {
			t.Errorf("principal = %+v", principal)
		}
	}
	for _, header := range []string{"Bearer wrong", "Bearer ", "Basic " + uploadToken, uploadToken} {
		if _, err := authenticator.Authenticate(context.Background(), request(header)); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Errorf("%q: err = %v, want ErrInvalidCredentials", header, err)
		}
	}
	if _, err := authenticator.Authenticate(context.Background(), request("")); !errors.Is(err, auth.ErrMissingCredentials) {
		t.Errorf("no header: err = %v, want ErrMissingCredentials", err)
	}
}

func TestEmptyTokenIsRefused(t *testing.T) {
	if _, err := NewTokenAuth(auth.TokenConfig{}); err == nil {
		t.Error("empty token: want an error")
	}
}
