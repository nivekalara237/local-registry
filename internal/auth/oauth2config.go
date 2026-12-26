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
	// Login lets people log in to the web interface with this issuer (auth.type oidc).
	Login *OIDCLogin `json:"login,omitempty" yaml:"login,omitempty"`
}

// DefaultLoginScopes are the scopes a login asks for when login.scopes is empty.
var DefaultLoginScopes = []string{"openid", "email", "profile"}

// LoginCallbackPath is the path, after public-url, where the issuer sends a browser back after
// a redirect login; %s is the name of the issuer.
const LoginCallbackPath = "/auth/oidc/%s/callback"

// LogoutCallbackPath is the path, after public-url, where the issuer sends a browser back after
// a logout at the issuer (OpenID Connect RP-Initiated Logout 1.0); %s is the name of the issuer.
const LogoutCallbackPath = "/auth/oidc/%s/logout/callback"

// OIDCLogin is issuers[].login: how a browser logs in with the issuer (auth.type oidc), by a
// redirect to its login page, or by the login form of the web interface (self-login). The
// issuer's audience, claims and permissions apply to the ID tokens obtained.
type OIDCLogin struct {
	// ClientID is the client registered at the issuer; the audience must hold it.
	ClientID string `json:"client-id" yaml:"client-id"`
	// ClientSecret authenticates the client to the issuer's token endpoint. Never printed.
	ClientSecret string `json:"client-secret" yaml:"client-secret"`
	// Label is the text of the login button (default: the name of the issuer).
	Label string `json:"label,omitempty" yaml:"label,omitempty"`
	// Scopes are asked for at the login; openid is always among them.
	Scopes Scopes `json:"scopes,omitempty" yaml:"scopes,omitempty"`
	// Redirect enables the login by redirect to the issuer's login page (default true).
	Redirect *bool `json:"redirect,omitempty" yaml:"redirect,omitempty"`
	// SelfLogin enables the login form of the web interface: the server checks the user name
	// and password at the issuer (password grant). Off by default: the server sees the password.
	SelfLogin bool `json:"self-login,omitempty" yaml:"self-login,omitempty"`
	// RedirectURL is where the issuer sends the browser back (default: public-url followed by
	// LoginCallbackPath). It must be registered at the issuer as is.
	RedirectURL string `json:"redirect-url,omitempty" yaml:"redirect-url,omitempty"`
	// LogoutRedirectURL is where the issuer sends the browser back after a logout at the issuer
	// (post_logout_redirect_uri; default: public-url followed by LogoutCallbackPath). It must be
	// registered at the issuer as is, and its path end with LogoutCallbackPath.
	LogoutRedirectURL string `json:"logout-redirect-url,omitempty" yaml:"logout-redirect-url,omitempty"`
}

// RedirectEnabled reports whether the login by redirect is on.
func (login OIDCLogin) RedirectEnabled() bool { return login.Redirect == nil || *login.Redirect }

// CallbackURL returns where the issuer named name sends the browser back: login.redirect-url,
// else publicURL followed by LoginCallbackPath; "" when neither is known.
func (login OIDCLogin) CallbackURL(name, publicURL string) string {
	switch {
	case login.RedirectURL != "":
		return login.RedirectURL
	case publicURL != "":
		return strings.TrimSuffix(publicURL, "/") + fmt.Sprintf(LoginCallbackPath, name)
	default:
		return ""
	}
}

// LogoutCallbackURL returns where the issuer named name sends the browser back after a logout
// at the issuer: login.logout-redirect-url, else publicURL followed by LogoutCallbackPath; ""
// when neither is known (the logout at the issuer is then not offered).
func (login OIDCLogin) LogoutCallbackURL(name, publicURL string) string {
	switch {
	case login.LogoutRedirectURL != "":
		return login.LogoutRedirectURL
	case publicURL != "":
		return strings.TrimSuffix(publicURL, "/") + fmt.Sprintf(LogoutCallbackPath, name)
	default:
		return ""
	}
}

// CheckLogoutCallbackURL checks the address the issuer named name sends the browser back to
// after a logout: an absolute URL as CheckKeyURL wants it, whose path ends with
// LogoutCallbackPath, the route that receives it (a reverse proxy may add a prefix).
func CheckLogoutCallbackURL(name, address string) error {
	if err := CheckKeyURL(address); err != nil {
		return err
	}
	parsed, err := url.Parse(address)
	if err != nil {
		return err
	}
	if want := fmt.Sprintf(LogoutCallbackPath, name); !strings.HasSuffix(parsed.Path, want) {
		return fmt.Errorf("the path of %q must end with %s", address, want)
	}
	if parsed.Fragment != "" || parsed.RawQuery != "" {
		return fmt.Errorf("%q must have no query or fragment", address)
	}
	return nil
}

// HasLogin reports whether one issuer of cfg has a login block.
func (cfg *OAuth2Config) HasLogin() bool {
	return cfg != nil && slices.ContainsFunc(cfg.Issuers, func(issuer Issuer) bool { return issuer.Login != nil })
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
		if issuer.Login != nil {
			login := *issuer.Login
			if login.Label == "" {
				login.Label = issuer.Name
			}
			if len(login.Scopes) == 0 {
				login.Scopes = slices.Clone(DefaultLoginScopes)
			} else if !slices.Contains(login.Scopes, "openid") {
				login.Scopes = append(Scopes{"openid"}, login.Scopes...)
			}
			issuer.Login = &login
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
		if issuer.Login != nil {
			problems = append(problems, issuer.Login.validate(key+".login", issuer.Name, issuer.Audience)...)
		}
	}
	return errors.Join(problems...)
}

// validate checks a login block on its own; the checks that need the rest of the configuration
// (auth.type, sessions, public-url) are in ValidateLogin.
func (login OIDCLogin) validate(key, name string, audience []string) []error {
	var problems []error
	add := func(format string, args ...any) { problems = append(problems, fmt.Errorf(format, args...)) }
	switch {
	case login.ClientID == "":
		add("%s.client-id is required", key)
	case !slices.Contains(audience, login.ClientID):
		add("%s.client-id: add %q to the audience of the issuer: its ID tokens are made for it", key, login.ClientID)
	}
	if login.ClientSecret == "" {
		add("%s.client-secret is required", key)
	}
	if !login.RedirectEnabled() && !login.SelfLogin {
		add("%s: redirect and self-login are both off: enable one, or remove login", key)
	}
	if login.RedirectURL != "" {
		if err := CheckKeyURL(login.RedirectURL); err != nil {
			add("%s.redirect-url: %v", key, err)
		}
	}
	if login.LogoutRedirectURL != "" {
		if err := CheckLogoutCallbackURL(name, login.LogoutRedirectURL); err != nil {
			add("%s.logout-redirect-url: %v", key, err)
		}
	}
	return problems
}

// ValidateLogin checks the login blocks against the rest of the auth section: they are read
// with auth.type oidc only, which needs at least one of them, and login sessions.
func ValidateLogin(cfg AuthConfig) error {
	method := cfg.Type.Canonical()
	hasLogin := cfg.OAuth2.HasLogin()
	switch {
	case method == AuthMethodOIDC && !hasLogin:
		return errors.New("auth.type oidc needs a login block on one issuer of auth.oauth2.issuers")
	case method != AuthMethodOIDC && hasLogin:
		return fmt.Errorf("auth.oauth2.issuers[].login is read with auth.type oidc only (auth.type is %q)", cfg.Type)
	case hasLogin && !cfg.Session.Enable:
		return errors.New("auth.type oidc needs login sessions: set auth.session.enable: true")
	}
	return nil
}

// ValidateCallbacks checks that each redirect login knows where the issuer sends the browser
// back: its redirect-url, or publicURL (public-url) followed by LoginCallbackPath, in https
// (http towards the loopback only).
func ValidateCallbacks(cfg *OAuth2Config, publicURL string) error {
	if cfg == nil {
		return nil
	}
	var problems []error
	for _, issuer := range cfg.Issuers {
		if issuer.Login == nil || !issuer.Login.RedirectEnabled() {
			continue
		}
		callback := issuer.Login.CallbackURL(issuer.Name, publicURL)
		if callback == "" {
			problems = append(problems, fmt.Errorf("auth.oauth2.issuers[%s].login: a redirect login needs public-url or redirect-url, to tell the issuer where to send the browser back", issuer.Name))
		} else if err := CheckKeyURL(callback); err != nil {
			problems = append(problems, fmt.Errorf("auth.oauth2.issuers[%s].login: the callback %v", issuer.Name, err))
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
