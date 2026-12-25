// Package oauth2 verifies the JWTs of auth.type oauth2, issued by the identity providers and the
// CI listed in auth.oauth2.issuers.
package oauth2

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
)

// OAuth2Authenticator accepts the JWTs of the configured issuers.
type OAuth2Authenticator struct {
	// cfg is the configuration with its defaults applied.
	cfg auth.OAuth2Config
	// issuers are the trusted issuers, by the value of their iss claim.
	issuers map[string]*trustedIssuer
	now     func() time.Time
}

// trustedIssuer is one issuer of the configuration, with its keys.
type trustedIssuer struct {
	config auth.Issuer
	keys   *issuerKeys
}

// Scheme is the Authorization scheme of the JWTs (Bearer by default).
func (a *OAuth2Authenticator) Scheme() string { return a.cfg.Token.Scheme }

// Challenge is the WWW-Authenticate value of a 401 answer.
func (a *OAuth2Authenticator) Challenge() string { return a.cfg.Token.Scheme }

// NewOAuth2Authenticator checks cfg, with its defaults applied, and reads the key files. The
// keys of a JWKS are fetched by Run, or by the first token of the issuer.
func NewOAuth2Authenticator(cfg *auth.OAuth2Config) (*OAuth2Authenticator, error) {
	if cfg == nil || len(cfg.Issuers) == 0 {
		return nil, errors.New("auth.type oauth2 needs auth.oauth2.issuers")
	}
	withDefaults := cfg.WithDefaults()
	if err := withDefaults.Validate(); err != nil {
		return nil, err
	}
	authenticator := &OAuth2Authenticator{cfg: withDefaults, issuers: map[string]*trustedIssuer{}, now: time.Now}
	client := newKeyClient()
	for _, issuer := range withDefaults.Issuers {
		keys, err := newIssuerKeys(issuer, withDefaults.JWKSRefresh, client)
		if err != nil {
			return nil, err
		}
		authenticator.issuers[issuer.Issuer] = &trustedIssuer{config: issuer, keys: keys}
	}
	return authenticator, nil
}

// Run keeps the keys of every issuer up to date until ctx ends.
func (a *OAuth2Authenticator) Run(ctx context.Context) {
	var group sync.WaitGroup
	for _, issuer := range a.issuers {
		group.Go(func() { issuer.keys.Run(ctx) })
	}
	group.Wait()
}

// Authenticate verifies the JWT of request and returns its caller. Every refusal is
// auth.ErrInvalidCredentials; its Failure tells the audit log why, never with the token.
//
// The order matters: the payload is read before the signature is checked only to pick the
// issuer by iss; nothing else in it is trusted until the signature of that issuer matches.
func (a *OAuth2Authenticator) Authenticate(ctx context.Context, request *http.Request) (*auth.Principal, error) {
	scheme, token, _ := strings.Cut(request.Header.Get("Authorization"), " ")
	token = strings.TrimSpace(token)
	switch {
	case !strings.EqualFold(scheme, a.cfg.Token.Scheme) || token == "":
		return nil, auth.ErrInvalidCredentials
	case len(token) > int(a.cfg.Token.MaxSize):
		return nil, refuse("token larger than max-size")
	}

	jws, err := parseCompactJWS(token, auth.SupportedOAuth2Algorithms)
	if err != nil {
		return nil, err
	}
	claims, err := decodeClaims(jws.payload)
	if err != nil {
		return nil, err
	}
	issuerClaim, _ := claims["iss"].(string)
	issuer, trusted := a.issuers[issuerClaim]
	if !trusted {
		return nil, refuse("unknown issuer " + quoteReason(issuerClaim))
	}
	config := issuer.config
	if !slices.Contains(config.Algorithms, jws.header.Algorithm) {
		return nil, refuse("algorithm " + quoteReason(jws.header.Algorithm) + " not allowed for issuer " + config.Name)
	}
	key, err := issuer.keys.find(ctx, jws.header.KeyID, jws.header.Algorithm)
	if err != nil {
		return nil, err
	}
	if err := verifySignature(jws.header.Algorithm, key.key, jws.signingInput, jws.signature); err != nil {
		return nil, err
	}

	// The claims can be trusted from here on.
	if err := claims.checkTimes(a.now(), a.cfg.ClockSkew); err != nil {
		return nil, err
	}
	if err := claims.checkAudience(config.Audience); err != nil {
		return nil, err
	}
	if err := claims.checkRequired(config.RequiredClaims); err != nil {
		return nil, err
	}
	principal, err := principalOf(config, claims)
	if err != nil {
		return nil, err
	}
	principal.ExpiresAt, _, _ = claims.timeAt("exp") // checked by checkTimes
	return principal, nil
}

// principalOf builds the caller from the verified claims of a token of issuer.
func principalOf(issuer auth.Issuer, claims claimSet) (*auth.Principal, error) {
	subject, count := claims.stringAt(issuer.Claims.Subject)
	switch {
	case count == 0 || subject == "":
		return nil, refuse("subject claim " + quoteReason(issuer.Claims.Subject) + " missing")
	case count > 1:
		return nil, refuse("subject claim " + quoteReason(issuer.Claims.Subject) + " ambiguous")
	}
	name, _ := claims.stringAt(issuer.Claims.Name)
	if name == "" {
		name = subject
	}
	email, _ := claims.stringAt(issuer.Claims.Email)
	tokenPermissions := claims.listAt(issuer.Claims.Permissions)
	roles := claims.listAt(issuer.Claims.Roles)
	return &auth.Principal{
		Subject:          "oauth2:" + issuer.Name + ":" + subject,
		Name:             name,
		Email:            email,
		Method:           auth.AuthMethodOAuth2,
		Permissions:      grantedPermissions(issuer.Permissions, tokenPermissions, roles),
		TokenPermissions: tokenPermissions,
		Roles:            roles,
	}, nil
}

// grantedPermissions returns the permissions of the server a token gets: DefaultPermissions
// (read) without permissions; otherwise each permission whose entry matches the token: any-token,
// or one of its roles among the roles of the token, or one of its permissions among the
// permissions of the token. A permission left out is not granted.
func grantedPermissions(permissions *auth.OAuth2Permissions, tokenPermissions, roles []string) []auth.Permission {
	if permissions == nil {
		return slices.Clone(auth.DefaultPermissions)
	}
	matches := func(entry *auth.OAuth2Permission) bool {
		return entry != nil && (entry.AnyToken ||
			slices.ContainsFunc(entry.Roles, func(role string) bool { return slices.Contains(roles, role) }) ||
			slices.ContainsFunc(entry.Permissions, func(permission string) bool { return slices.Contains(tokenPermissions, permission) }))
	}
	entries := permissions.Entries()
	var granted []auth.Permission
	for _, permission := range auth.AllPermissions {
		if matches(entries[permission]) {
			granted = append(granted, permission)
		}
	}
	return granted
}
