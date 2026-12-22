// Package provider builds the authenticators of a configuration. It is the only package that
// imports every mechanism, so the mechanisms only depend on package auth.
package provider

import (
	"fmt"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/auth/basic"
	"github.com/nivekalara237/local-registry/internal/auth/token"
)

// New returns the authenticators of cfg:
//   - type token (or empty): the upload token, or an empty chain (read-only server) without one;
//   - type basic: the users, plus the upload token when one is set (Bearer for the CI);
//   - jwt, oidc, ldap: not implemented yet, an error.
func New(cfg auth.AuthConfig) (auth.Chain, error) {
	switch cfg.Type {
	case "", auth.AuthMethodToken:
		return withToken(nil, cfg.Token)

	case auth.AuthMethodBasic:
		basicAuthenticator, err := basic.NewBasicAuth(cfg.Basic)
		if err != nil {
			return nil, err
		}
		return withToken(auth.Chain{basicAuthenticator}, cfg.Token)

	case auth.AuthMethodJWT, auth.AuthMethodOIDC, auth.AuthMethodLDAP:
		return nil, fmt.Errorf("%w: auth.type %s is not implemented yet: use token or basic", auth.ErrUnsupportedMethod, cfg.Type)

	default:
		return nil, fmt.Errorf("%w: auth.type %q (want token, basic, jwt, oidc or ldap)", auth.ErrUnsupportedMethod, cfg.Type)
	}
}

// withToken appends the upload token authenticator to chain when a token is configured.
func withToken(chain auth.Chain, cfg auth.TokenConfig) (auth.Chain, error) {
	if cfg.Value == "" {
		return chain, nil
	}
	tokenAuthenticator, err := token.NewTokenAuth(cfg)
	if err != nil {
		return nil, err
	}
	return append(chain, tokenAuthenticator), nil
}
