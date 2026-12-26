// Package oauth2 verifies the JWTs of auth.type oauth2, issued by the identity providers and the
// CI listed in auth.oauth2.issuers.
package oauth2

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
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
	if err := a.checkSignedBy(ctx, issuer, jws, claims); err != nil {
		return nil, err
	}

	// The claims can be trusted from here on.
	config := issuer.config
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

// checkSignedBy checks that issuer signed jws with an allowed algorithm and one of its keys,
// and that the dates of claims, its payload, are valid now.
func (a *OAuth2Authenticator) checkSignedBy(ctx context.Context, issuer *trustedIssuer, jws *compactJWS, claims claimSet) error {
	if !slices.Contains(issuer.config.Algorithms, jws.header.Algorithm) {
		return refuse("algorithm " + quoteReason(jws.header.Algorithm) + " not allowed for issuer " + issuer.config.Name)
	}
	key, err := issuer.keys.find(ctx, jws.header.KeyID, jws.header.Algorithm)
	if err != nil {
		return err
	}
	if err := verifySignature(jws.header.Algorithm, key.key, jws.signingInput, jws.signature); err != nil {
		return err
	}
	return claims.checkTimes(a.now(), a.cfg.ClockSkew)
}

// VerifyIDToken verifies an ID token that the issuer named issuerName handed to its login
// client (auth.type oidc), and returns the person it names, with the method oidc. Besides the
// checks of Authenticate (signature, dates, required claims), the token must name this issuer
// in iss, be made for the client of the login (aud, and azp when present or when aud holds
// several values), and carry nonce when nonce is not empty: a redirect login sends one, the
// password grant of a self-login does not. The session of the person follows auth.session, not
// the expiry of the token: ExpiresAt stays zero.
func (a *OAuth2Authenticator) VerifyIDToken(ctx context.Context, issuerName, token, nonce string) (*auth.Principal, error) {
	issuer := a.issuerNamed(issuerName)
	if issuer == nil || issuer.config.Login == nil {
		return nil, fmt.Errorf("oauth2: issuer %q has no login", issuerName)
	}
	config, clientID := issuer.config, issuer.config.Login.ClientID
	if len(token) > int(a.cfg.Token.MaxSize) {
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
	// The issuer is the one the login started with, never the one the token names: a token of
	// another trusted issuer cannot end a login (mix-up).
	if issuerClaim, _ := claims["iss"].(string); issuerClaim != config.Issuer {
		return nil, refuse("issuer mismatch " + quoteReason(issuerClaim))
	}
	if err := a.checkSignedBy(ctx, issuer, jws, claims); err != nil {
		return nil, err
	}

	// The claims can be trusted from here on.
	audiences := claims.audiences()
	authorizedParty, hasAuthorizedParty := claims["azp"].(string)
	switch {
	case !slices.Contains(audiences, clientID):
		return nil, refuse("audience mismatch")
	case hasAuthorizedParty && authorizedParty != clientID:
		return nil, refuse("authorized party mismatch")
	case len(audiences) > 1 && !hasAuthorizedParty:
		return nil, refuse("several audiences without azp")
	}
	if nonce != "" {
		sent, _ := claims["nonce"].(string)
		if subtle.ConstantTimeCompare([]byte(sent), []byte(nonce)) != 1 {
			return nil, refuse("nonce mismatch")
		}
	}
	if err := claims.checkRequired(config.RequiredClaims); err != nil {
		return nil, err
	}
	principal, err := principalOf(config, claims)
	if err != nil {
		return nil, err
	}
	principal.Method = auth.AuthMethodOIDC
	return principal, nil
}

// LoginEndpoints returns the authorization and token endpoints of the issuer named issuerName,
// read in its discovery document.
func (a *OAuth2Authenticator) LoginEndpoints(ctx context.Context, issuerName string) (Endpoints, error) {
	issuer := a.issuerNamed(issuerName)
	if issuer == nil {
		return Endpoints{}, fmt.Errorf("oauth2: no issuer named %q", issuerName)
	}
	return issuer.keys.loginEndpoints(ctx)
}

// KnownLoginEndpoints returns the endpoints of the issuer named issuerName kept from its last
// discovery, without reading it: empty when unknown yet. For the answers that must not wait for
// the issuer, such as GET /capabilities.
func (a *OAuth2Authenticator) KnownLoginEndpoints(issuerName string) Endpoints {
	issuer := a.issuerNamed(issuerName)
	if issuer == nil {
		return Endpoints{}
	}
	return issuer.keys.knownEndpoints()
}

// issuerNamed returns the trusted issuer whose name is name, or nil.
func (a *OAuth2Authenticator) issuerNamed(name string) *trustedIssuer {
	for _, issuer := range a.issuers {
		if issuer.config.Name == name {
			return issuer
		}
	}
	return nil
}

// principalOf builds the caller from the verified claims of a token of issuer.
func principalOf(issuer auth.Issuer, claims claimSet) (*auth.Principal, error) {
	subject, count := claims.stringAt(issuer.Claims.Subject)
	switch {
	case count > 1: // stringAt gives "" then: check it before the missing subject
		return nil, refuse("subject claim " + quoteReason(issuer.Claims.Subject) + " ambiguous")
	case count == 0 || subject == "":
		return nil, refuse("subject claim " + quoteReason(issuer.Claims.Subject) + " missing")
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
