// Package provider builds the authenticators of a configuration. It is the only package that
// imports every mechanism, so the mechanisms only depend on package auth.
package provider

import (
	"fmt"
	"strings"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/auth/basic"
	"github.com/nivekalara237/local-registry/internal/auth/oauth2"
	"github.com/nivekalara237/local-registry/internal/auth/token"
)

// New returns the authenticators of cfg:
//   - type token (or empty): the upload token, or an empty chain (read-only server) without one;
//   - type basic: the users, plus the upload token when one is set (Bearer for the CI);
//   - type oauth2 (or its alias jwt): the JWTs of the issuers of auth.oauth2, plus the upload token when one is set;
//   - type oidc: as oauth2; the browser login of the issuers with a login block is served by the
//     login routes;
//   - ldap: not implemented yet, an error.
func New(cfg auth.AuthConfig) (auth.Chain, error) {
	switch cfg.Type.Canonical() {
	case "", auth.AuthMethodToken:
		return withToken(nil, cfg.Token)

	case auth.AuthMethodBasic:
		basicAuthenticator, err := basic.NewBasicAuth(cfg.Basic)
		if err != nil {
			return nil, err
		}
		return withToken(auth.Chain{basicAuthenticator}, cfg.Token)
	case auth.AuthMethodOAuth2, auth.AuthMethodOIDC:
		// oidc is oauth2 plus the browser login of the issuers with a login block: their tokens
		// are accepted as Bearer the same way.
		if err := auth.ValidateLogin(cfg); err != nil {
			return nil, err
		}
		return jwtChain(cfg)
	case auth.AuthMethodLDAP:
		return nil, fmt.Errorf("%w: auth.type %s is not implemented yet: use token, basic, oauth2 or oidc", auth.ErrUnsupportedMethod, cfg.Type)

	default:
		return nil, fmt.Errorf("%w: auth.type %q (want token, basic, oauth2, oidc or ldap)", auth.ErrUnsupportedMethod, cfg.Type)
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

// jwtChain returns the authenticators of auth.type oauth2. With an upload token and the JWTs on
// the same scheme (Bearer by default), one bearerSwitch tells them apart by their shape.
func jwtChain(cfg auth.AuthConfig) (auth.Chain, error) {
	jwtAuthenticator, err := oauth2.NewOAuth2Authenticator(cfg.OAuth2)
	if err != nil {
		return nil, err
	}
	if cfg.Token.Value == "" {
		return auth.Chain{jwtAuthenticator}, nil
	}
	tokenAuthenticator, err := token.NewTokenAuth(cfg.Token)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(jwtAuthenticator.Scheme(), tokenAuthenticator.Scheme()) {
		return auth.Chain{bearerSwitch{jwt: jwtAuthenticator, uploadToken: tokenAuthenticator}}, nil
	}
	return auth.Chain{jwtAuthenticator, tokenAuthenticator}, nil
}

// OAuth2Of returns the authenticator of the JWTs of chain, which also verifies the ID tokens of
// the logins of auth.type oidc; nil when chain has none.
func OAuth2Of(chain auth.Chain) *oauth2.OAuth2Authenticator {
	for _, authenticator := range chain {
		switch found := authenticator.(type) {
		case *oauth2.OAuth2Authenticator:
			return found
		case bearerSwitch:
			return found.jwt
		}
	}
	return nil
}
