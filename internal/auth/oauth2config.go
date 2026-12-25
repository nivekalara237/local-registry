package auth

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Defaults of auth.oauth2, when the configuration leaves a value at zero.
const (
	DefaultOAuth2ClockSkew   = 60 * time.Second
	DefaultOAuth2JWKSRefresh = time.Hour
	DefaultOAuth2Scheme      = "Bearer"
	// DefaultOAuth2MaxSize is the longest token read, in bytes: a JWT with many groups stays far below.
	DefaultOAuth2MaxSize = 16 * 1024
	DefaultOAuth2Subject = "sub"
)

// DefaultOAuth2Algorithms are the signature algorithms an issuer accepts when it lists none.
var DefaultOAuth2Algorithms = []string{"RS256", "RS384", "RS512", "PS256", "ES256", "ES384", "EdDSA"}

// SupportedOAuth2Algorithms are the algorithms may list: asymmetric only, so a
// leaked verification key cannot sign. none and the HS* family are refused.
var SupportedOAuth2Algorithms = []string{
	"RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512", "EdDSA",
}

// OAuth2Config is auth.oauth2: the issuers whose JWTs auth.type oauth2 accepts. The server only
// verifies the tokens (signature, issuer, audience, expiry); it never asks for one.
type OAuth2Config struct {
	// ClockSkew is the tolerance on exp, nbf and iat.
	ClockSkew time.Duration `json:"clock-skew,omitempty" yaml:"clock-skew,omitempty"`
	// JWKSRefresh is how often the keys of the issuers are fetched again.
	JWKSRefresh time.Duration `json:"jwks-refresh,omitempty" yaml:"jwks-refresh,omitempty"`
	Token       *OAuth2Token  `json:"token,omitempty" yaml:"token,omitempty"`
	Issuers     []Issuer      `json:"issuers" yaml:"issuers"`
}

// OAuth2Token tells how a JWT is read from the Authorization header.
type OAuth2Token struct {
	// Scheme is the Authorization scheme of the JWTs; with Bearer, they share it with the upload
	// token, told apart by their shape.
	Scheme string `json:"scheme,omitempty" yaml:"scheme,omitempty"`
	// MaxSize is the longest token read, in bytes; a longer one is refused unread.
	MaxSize int16 `json:"max-size,omitempty" yaml:"max-size,omitempty"`
}

// OAuth2Permission tells which tokens get one permission of the server: every valid token
// (AnyToken), or the tokens holding one of Roles in their roles, or one of Permissions in their
// permissions (see Claims). One match is enough.
type OAuth2Permission struct {
	AnyToken bool `json:"any-token,omitempty" yaml:"any-token,omitempty"`
	// Roles and Permissions are a list, or a single name: roles: lr-publishers.
	Roles       Scopes `json:"roles,omitempty" yaml:"roles,omitempty"`
	Permissions Scopes `json:"permissions,omitempty" yaml:"permissions,omitempty"`
}

// grantsNothing reports whether the entry can match no token: a mistake, as leaving the
// permission out says the same.
func (permission OAuth2Permission) grantsNothing() bool {
	return !permission.AnyToken && len(permission.Roles) == 0 && len(permission.Permissions) == 0
}

// OAuth2Permissions maps the permissions of the server to the roles and permissions the issuer
// writes in its tokens. A permission left out is granted to no token. Without it, every valid
// token of the issuer gets DefaultPermissions (read).
type OAuth2Permissions struct {
	Read          *OAuth2Permission `json:"read,omitempty" yaml:"read,omitempty"`
	Publish       *OAuth2Permission `json:"publish,omitempty" yaml:"publish,omitempty"`
	Delete        *OAuth2Permission `json:"delete,omitempty" yaml:"delete,omitempty"`
	UpdateProduct *OAuth2Permission `json:"update-product,omitempty" yaml:"update-product,omitempty"`
}

// Claims are the paths of the claims read from a token, such as sub, realm_access.roles or
// roles.name. A segment applied to an array is applied to each of its elements: roles.name
// reads the name of every object of roles.
type Claims struct {
	// Subject is the stable identifier of the caller (default sub).
	Subject string `json:"subject,omitempty" yaml:"subject,omitempty"`
	// Name is the readable name (default: the subject).
	Name  string `json:"name,omitempty" yaml:"name,omitempty"`
	Email string `json:"email,omitempty" yaml:"email,omitempty"`
	// Permissions are the permissions the issuer grants, such as the OAuth2 scopes (scope, scp)
	// or permissions.name for Casdoor.
	Permissions string `json:"permissions,omitempty" yaml:"permissions,omitempty"`
	// Roles are the roles or groups, such as realm_access.roles, groups or roles.name.
	Roles string `json:"roles,omitempty" yaml:"roles,omitempty"`
}

// Issuer is one identity provider, or one CI, whose tokens are accepted.
type Issuer struct {
	// Name identifies the issuer in the audit log and in the subject: lowercase letters, digits, -.
	Name string `json:"name" yaml:"name"`
	// Issuer is compared exactly with the iss claim, trailing slash included.
	Issuer string `json:"issuer" yaml:"issuer"`
	// Audience must hold one of the values of the aud claim.
	Audience []string `json:"audience" yaml:"audience"`
	// JWKSURL is where the keys are; empty means OIDC discovery from Issuer, unless
	// PublicKeyFile is set.
	JWKSURL string `json:"jwks-url,omitempty" yaml:"jwks-url,omitempty"`
	// PublicKeyFile holds PEM public keys, read once at start, without network.
	PublicKeyFile string `json:"public-key-file,omitempty" yaml:"public-key-file,omitempty"`
	// Algorithms are the accepted signature algorithms (default DefaultOAuth2Algorithms).
	Algorithms     []string           `json:"algorithms,omitempty" yaml:"algorithms,omitempty"`
	Claims         Claims             `json:"claims,omitzero" yaml:"claims,omitempty"`
	Permissions    *OAuth2Permissions `json:"permissions,omitempty" yaml:"permissions,omitempty"`
	RequiredClaims map[string]string  `json:"required-claims,omitempty" yaml:"required-claims,omitempty"`
}

// Entries returns each permission of the server with its entry, nil when left out.
func (permissions OAuth2Permissions) Entries() map[Permission]*OAuth2Permission {
	return map[Permission]*OAuth2Permission{
		PermissionRead:          permissions.Read,
		PermissionPublish:       permissions.Publish,
		PermissionDelete:        permissions.Delete,
		PermissionUpdateProduct: permissions.UpdateProduct,
	}
}

// KeySource tells where the keys of the issuer come from: "public-key-file", "jwks-url" or
// "discovery".
func (issuer Issuer) KeySource() string {
	switch {
	case issuer.PublicKeyFile != "":
		return "public-key-file"
	case issuer.JWKSURL != "":
		return "jwks-url"
	default:
		return "discovery"
	}
}

// WithDefaults returns a copy of cfg with the zero values replaced by their defaults. It does
// not change cfg, whose slices it copies before filling them.
func (cfg OAuth2Config) WithDefaults() OAuth2Config {
	if cfg.ClockSkew == 0 {
		cfg.ClockSkew = DefaultOAuth2ClockSkew
	}
	if cfg.JWKSRefresh == 0 {
		cfg.JWKSRefresh = DefaultOAuth2JWKSRefresh
	}
	token := OAuth2Token{}
	if cfg.Token != nil {
		token = *cfg.Token
	}
	if token.Scheme == "" {
		token.Scheme = DefaultOAuth2Scheme
	}
	if token.MaxSize == 0 {
		token.MaxSize = DefaultOAuth2MaxSize
	}
	cfg.Token = &token

	cfg.Issuers = slices.Clone(cfg.Issuers)
	for index := range cfg.Issuers {
		issuer := &cfg.Issuers[index]
		if len(issuer.Algorithms) == 0 {
			issuer.Algorithms = slices.Clone(DefaultOAuth2Algorithms)
		}
		if issuer.Claims.Subject == "" {
			issuer.Claims.Subject = DefaultOAuth2Subject
		}
		if issuer.Claims.Name == "" {
			issuer.Claims.Name = issuer.Claims.Subject
		}
	}
	return cfg
}

// Validate checks auth.oauth2 once its defaults are applied, and returns every problem found,
// each prefixed with the key at fault.
func (cfg OAuth2Config) Validate() error {
	var problems []error
	add := func(format string, args ...any) { problems = append(problems, fmt.Errorf(format, args...)) }

	if cfg.ClockSkew < 0 || cfg.JWKSRefresh < 0 {
		add("auth.oauth2: clock-skew and jwks-refresh cannot be negative")
	}
	if cfg.Token != nil {
		if strings.ContainsAny(cfg.Token.Scheme, " \t") {
			add("auth.oauth2.token.scheme: %q holds a space", cfg.Token.Scheme)
		}
		if cfg.Token.MaxSize < 0 {
			add("auth.oauth2.token.max-size cannot be negative")
		}
	}
	if len(cfg.Issuers) == 0 {
		add("auth.oauth2.issuers: no issuer configured")
	}

	names := map[string]bool{}
	issuerURLs := map[string]bool{}
	for index, issuer := range cfg.Issuers {
		key := fmt.Sprintf("auth.oauth2.issuers[%d]", index)
		if issuer.Name != "" {
			key = fmt.Sprintf("auth.oauth2.issuers[%s]", issuer.Name)
		}
		switch {
		case issuer.Name == "":
			add("%s.name is required", key)
		case !isIssuerName(issuer.Name):
			add("%s.name: use lowercase letters, digits and -", key)
		case names[issuer.Name]:
			add("%s.name: used twice", key)
		}
		names[issuer.Name] = true

		switch {
		case issuer.Issuer == "":
			add("%s.issuer is required", key)
		case issuerURLs[issuer.Issuer]:
			add("%s.issuer: %s is used by two issuers", key, issuer.Issuer)
		}
		issuerURLs[issuer.Issuer] = true

		if len(issuer.Audience) == 0 || slices.Contains(issuer.Audience, "") {
			add("%s.audience: at least one value, none empty: without it a token issued for another application would be accepted", key)
		}

		// The keys come from the network unless a local file holds them: that URL must be HTTPS.
		switch {
		case issuer.JWKSURL != "" && issuer.PublicKeyFile != "":
			add("%s: jwks-url and public-key-file are exclusive: keep one", key)
		case issuer.JWKSURL != "":
			if err := CheckKeyURL(issuer.JWKSURL); err != nil {
				add("%s.jwks-url: %v", key, err)
			}
		case issuer.PublicKeyFile == "" && issuer.Issuer != "":
			if err := CheckKeyURL(issuer.Issuer); err != nil {
				add("%s.issuer: %v (keys are discovered from it: set jwks-url or public-key-file otherwise)", key, err)
			}
		}

		for _, algorithm := range issuer.Algorithms {
			if !slices.Contains(SupportedOAuth2Algorithms, algorithm) {
				add("%s.algorithms: %q is not accepted: use %s", key, algorithm, strings.Join(SupportedOAuth2Algorithms, ", "))
			}
		}
		for name, path := range map[string]string{"subject": issuer.Claims.Subject, "name": issuer.Claims.Name,
			"email": issuer.Claims.Email, "permissions": issuer.Claims.Permissions, "roles": issuer.Claims.Roles} {
			if _, err := ParseClaimPath(path); path != "" && err != nil {
				add("%s.claims.%s: %v", key, name, err)
			}
		}
		for path := range issuer.RequiredClaims {
			if _, err := ParseClaimPath(path); err != nil {
				add("%s.required-claims: %v", key, err)
			}
		}
		if issuer.Permissions != nil {
			entries := issuer.Permissions.Entries()
			for _, name := range AllPermissions { // in a stable order
				if permission := entries[name]; permission != nil && permission.grantsNothing() {
					add("%s.permissions.%s: set any-token, roles or permissions (leave %s out to grant it to no token)", key, name, name)
				}
			}
		}
	}
	return errors.Join(problems...)
}

// isIssuerName reports whether name holds only lowercase letters, digits and -.
func isIssuerName(name string) bool {
	for _, char := range name {
		if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '-' {
			return false
		}
	}
	return true
}

// CheckKeyURL accepts an absolute https URL, or http towards the loopback (tests).
func CheckKeyURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("%q is not an absolute URL", raw)
	}
	switch parsed.Scheme {
	case "https":
		return nil
	case "http":
		host := parsed.Hostname()
		if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
			return nil
		}
	}
	return fmt.Errorf("%q must use https (http only towards localhost)", raw)
}

// ParseClaimPath splits the path of a claim into its segments: realm_access.roles gives
// realm_access and roles. A segment holding a dot is written between brackets and quotes:
// resource_access["local-registry"].roles, or ["urn:example.com:roles"].
func ParseClaimPath(path string) ([]string, error) {
	if path == "" {
		return nil, errors.New("empty claim path")
	}
	var segments []string
	rest := path
	for rest != "" {
		var segment string
		if strings.HasPrefix(rest, "[") {
			end := strings.Index(rest, `"]`)
			if !strings.HasPrefix(rest, `["`) || end < 0 {
				return nil, fmt.Errorf("claim path %q: write a bracketed segment as [\"name\"]", path)
			}
			segment, rest = rest[2:end], rest[end+2:]
		} else {
			end := strings.IndexAny(rest, ".[")
			if end < 0 {
				end = len(rest)
			}
			segment, rest = rest[:end], rest[end:]
		}
		if segment == "" {
			return nil, fmt.Errorf("claim path %q: empty segment", path)
		}
		segments = append(segments, segment)
		// A segment ends the path, or is followed by a dot or a bracketed segment.
		switch {
		case strings.HasPrefix(rest, "."):
			rest = rest[1:]
			if rest == "" {
				return nil, fmt.Errorf("claim path %q: empty segment", path)
			}
		case rest != "" && !strings.HasPrefix(rest, "["):
			return nil, fmt.Errorf("claim path %q: expected a dot after a bracketed segment", path)
		}
	}
	return segments, nil
}
