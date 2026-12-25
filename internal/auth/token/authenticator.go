// Package token authenticates the upload token sent as "Authorization: Bearer <token>".
package token

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/nivekalara237/local-registry/internal/audit"
	"github.com/nivekalara237/local-registry/internal/auth"
)

// TokenAuthenticator checks the Bearer token against the configured upload token.
type TokenAuthenticator struct {
	token   string
	tokenID string
}

// NewTokenAuth returns the authenticator of cfg.Value, which must not be empty.
func NewTokenAuth(cfg auth.TokenConfig) (*TokenAuthenticator, error) {
	if cfg.Value == "" {
		return nil, errors.New("token: the upload token is empty")
	}
	return &TokenAuthenticator{token: cfg.Value, tokenID: audit.TokenID(cfg.Value)}, nil
}

// Scheme implements auth.Authenticator.
func (a *TokenAuthenticator) Scheme() string { return "Bearer" }

// Challenge implements auth.Authenticator. A bare "Bearer", as the server always answered.
func (a *TokenAuthenticator) Challenge() string { return "Bearer" }

// Authenticate compares the Bearer token in constant time. The token is never logged.
func (a *TokenAuthenticator) Authenticate(_ context.Context, request *http.Request) (*auth.Principal, error) {
	header := request.Header.Get("Authorization")
	if header == "" {
		return nil, auth.ErrMissingCredentials
	}
	scheme, credentials, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return nil, auth.ErrInvalidCredentials
	}
	if credentials == "" || subtle.ConstantTimeCompare([]byte(credentials), []byte(a.token)) != 1 {
		return nil, auth.ErrInvalidCredentials
	}
	return &auth.Principal{
		Subject: "token:" + a.tokenID,
		Name:    "upload-token",
		Method:  auth.AuthMethodToken,
		TokenID: a.tokenID,
		// The upload token is the administrator's secret: it can do everything.
		Permissions: slices.Clone(auth.AllPermissions),
	}, nil
}
