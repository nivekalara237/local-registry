// Package auth authenticates the callers of the registry. Each mechanism (token, basic...)
// lives in its own sub-package and implements Authenticator; package provider builds them
// from the configuration.
package auth

import (
	"context"
	"net/http"
)

// Authenticator checks the credentials of one HTTP authorization scheme.
type Authenticator interface {
	// Scheme is the Authorization scheme this authenticator reads, such as "Bearer" or "Basic".
	Scheme() string
	// Challenge is the WWW-Authenticate value sent with a 401 answer.
	Challenge() string
	// Authenticate returns the caller of req, or ErrMissingCredentials / ErrInvalidCredentials.
	Authenticate(ctx context.Context, req *http.Request) (*Principal, error)
}

// WithPrincipal returns a copy of ctx carrying principal.
func WithPrincipal(ctx context.Context, principal *Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, principal)
}

// PrincipalFromContext returns the caller stored by WithPrincipal.
func PrincipalFromContext(ctx context.Context) (*Principal, bool) {
	principal, ok := ctx.Value(principalContextKey{}).(*Principal)
	return principal, ok
}
