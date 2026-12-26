package auth

import (
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func validOAuth2() OAuth2Config {
	return OAuth2Config{Issuers: []Issuer{{
		Name: "corp-sso", Issuer: "https://sso.example.com/realms/main", Audience: []string{"local-registry"},
	}}}
}

func TestOAuth2Defaults(t *testing.T) {
	cfg := validOAuth2()
	withDefaults := cfg.WithDefaults()
	issuer := withDefaults.Issuers[0]
	switch {
	case withDefaults.ClockSkew != time.Minute, withDefaults.JWKSRefresh != time.Hour:
		t.Errorf("durations = %v, %v", withDefaults.ClockSkew, withDefaults.JWKSRefresh)
	case withDefaults.Token.Scheme != "Bearer", withDefaults.Token.MaxSize != DefaultOAuth2MaxSize:
		t.Errorf("token = %+v", withDefaults.Token)
	case issuer.Claims.Subject != "sub", issuer.Claims.Name != "sub":
		t.Errorf("claims = %+v", issuer.Claims)
	case !slices.Equal(issuer.Algorithms, DefaultOAuth2Algorithms), issuer.KeySource() != "discovery":
		t.Errorf("issuer = %+v", issuer)
	}
	// The original is left unchanged.
	if cfg.Token != nil || cfg.Issuers[0].Algorithms != nil {
		t.Errorf("WithDefaults changed its receiver: %+v", cfg)
	}
	if err := withDefaults.Validate(); err != nil {
		t.Errorf("valid configuration: %v", err)
	}
}

func TestOAuth2YAML(t *testing.T) {
	var cfg OAuth2Config
	err := yaml.Unmarshal([]byte(`
clock-skew: 30s
jwks-refresh: 15m
token: {scheme: JWT, max-size: 8192}
issuers:
  - name: zitadel
    issuer: https://corp.zitadel.cloud
    audience: ["123"]
    claims: {permissions: scope, roles: "urn:zitadel:iam:org:project:roles"}
    login:
      client-id: "123"
      client-secret: s3cret
      scopes: email, profile
      redirect: false
      self-login: true
`), &cfg)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ClockSkew != 30*time.Second || cfg.JWKSRefresh != 15*time.Minute || cfg.Token.MaxSize != 8192 ||
		cfg.Issuers[0].Claims.Roles != "urn:zitadel:iam:org:project:roles" || cfg.Issuers[0].Claims.Permissions != "scope" {
		t.Errorf("decoded = %+v", cfg)
	}
	login := cfg.Issuers[0].Login
	if login == nil || login.ClientID != "123" || login.RedirectEnabled() || !login.SelfLogin ||
		!slices.Equal(login.Scopes, Scopes{"email", "profile"}) {
		t.Errorf("login = %+v", login)
	}
}

// loginIssuer is validOAuth2 with a login block.
func loginIssuer() OAuth2Config {
	cfg := validOAuth2()
	cfg.Issuers[0].Login = &OIDCLogin{ClientID: "local-registry", ClientSecret: "s3cret"}
	return cfg
}

func TestLoginDefaults(t *testing.T) {
	cfg := loginIssuer()
	login := cfg.WithDefaults().Issuers[0].Login
	if login.Label != "corp-sso" || !slices.Equal(login.Scopes, DefaultLoginScopes) || !login.RedirectEnabled() || login.SelfLogin {
		t.Errorf("login with defaults = %+v", login)
	}
	if cfg.Issuers[0].Login.Label != "" {
		t.Error("WithDefaults changed the configuration")
	}
	// openid is always asked for.
	cfg.Issuers[0].Login.Scopes = Scopes{"groups"}
	if got := cfg.WithDefaults().Issuers[0].Login.Scopes; !slices.Equal(got, Scopes{"openid", "groups"}) {
		t.Errorf("scopes = %q", got)
	}

	if got := (OIDCLogin{}).CallbackURL("kc", "https://registry.example.com/"); got != "https://registry.example.com/auth/oidc/kc/callback" {
		t.Errorf("callback from public-url = %q", got)
	}
	if got := (OIDCLogin{RedirectURL: "https://lr.example.com/cb"}).CallbackURL("kc", "https://other.example.com"); got != "https://lr.example.com/cb" {
		t.Errorf("redirect-url = %q", got)
	}

	// The logout callback: logout-redirect-url, else public-url, else none (no logout at the issuer).
	if got := (OIDCLogin{}).LogoutCallbackURL("kc", "https://registry.example.com/"); got != "https://registry.example.com/auth/oidc/kc/logout/callback" {
		t.Errorf("logout callback from public-url = %q", got)
	}
	logoutURL := "https://lr.example.com/registry/auth/oidc/kc/logout/callback"
	if got := (OIDCLogin{LogoutRedirectURL: logoutURL}).LogoutCallbackURL("kc", "https://other.example.com"); got != logoutURL {
		t.Errorf("logout-redirect-url = %q", got)
	}
	if got := (OIDCLogin{}).LogoutCallbackURL("kc", ""); got != "" {
		t.Errorf("no public-url: logout callback = %q, want none", got)
	}
}

func TestLoginValidate(t *testing.T) {
	off := false
	cases := map[string]struct {
		change  func(*OIDCLogin)
		wantErr string
	}{
		"no client id":        {func(l *OIDCLogin) { l.ClientID = "" }, "login.client-id is required"},
		"client not audience": {func(l *OIDCLogin) { l.ClientID = "other" }, `add "other" to the audience`},
		"no secret":           {func(l *OIDCLogin) { l.ClientSecret = "" }, "login.client-secret is required"},
		"both modes off":      {func(l *OIDCLogin) { l.Redirect = &off }, "redirect and self-login are both off"},
		"http redirect url":   {func(l *OIDCLogin) { l.RedirectURL = "http://lr.example.com/cb" }, "must use https"},
		"http logout url": {func(l *OIDCLogin) {
			l.LogoutRedirectURL = "http://lr.example.com/auth/oidc/corp-sso/logout/callback"
		}, "logout-redirect-url: \"http://lr.example.com/auth/oidc/corp-sso/logout/callback\" must use https"},
		"logout url of another route": {func(l *OIDCLogin) {
			l.LogoutRedirectURL = "https://lr.example.com/auth/oidc/corp-sso/callback"
		}, "must end with /auth/oidc/corp-sso/logout/callback"},
		"logout url of another issuer": {func(l *OIDCLogin) {
			l.LogoutRedirectURL = "https://lr.example.com/auth/oidc/other/logout/callback"
		}, "must end with /auth/oidc/corp-sso/logout/callback"},
		"logout url with a query": {func(l *OIDCLogin) {
			l.LogoutRedirectURL = "https://lr.example.com/auth/oidc/corp-sso/logout/callback?x=1"
		}, "must have no query or fragment"},
	}
	for name, tc := range cases {
		cfg := loginIssuer()
		tc.change(cfg.Issuers[0].Login)
		if err := cfg.WithDefaults().Validate(); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.wantErr)
		}
	}
	if err := loginIssuer().WithDefaults().Validate(); err != nil {
		t.Errorf("valid login: %v", err)
	}
	// A reverse proxy may put the registry under a prefix.
	withLogout := loginIssuer()
	withLogout.Issuers[0].Login.LogoutRedirectURL = "https://lr.example.com/registry/auth/oidc/corp-sso/logout/callback"
	if err := withLogout.WithDefaults().Validate(); err != nil {
		t.Errorf("valid logout-redirect-url: %v", err)
	}
}

func TestValidateLogin(t *testing.T) {
	withLogin := loginIssuer()
	plain := validOAuth2()
	cases := map[string]struct {
		cfg     AuthConfig
		wantErr string
	}{
		"oidc without login": {AuthConfig{Type: AuthMethodOIDC, OAuth2: &plain, Session: SessionConfig{Enable: true}}, "needs a login block"},
		"login with oauth2":  {AuthConfig{Type: AuthMethodOAuth2, OAuth2: &withLogin}, "read with auth.type oidc only"},
		"oidc no sessions":   {AuthConfig{Type: AuthMethodOIDC, OAuth2: &withLogin}, "auth.session.enable"},
		"oidc":               {AuthConfig{Type: AuthMethodOIDC, OAuth2: &withLogin, Session: SessionConfig{Enable: true}}, ""},
		"oauth2 alone":       {AuthConfig{Type: AuthMethodOAuth2, OAuth2: &plain}, ""},
	}
	for name, tc := range cases {
		err := ValidateLogin(tc.cfg)
		if (tc.wantErr == "" && err != nil) || (tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr))) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.wantErr)
		}
	}

	// A redirect login needs public-url or redirect-url; a self-login does not.
	if err := ValidateCallbacks(&withLogin, ""); err == nil || !strings.Contains(err.Error(), "needs public-url or redirect-url") {
		t.Errorf("no public-url: %v", err)
	}
	if err := ValidateCallbacks(&withLogin, "http://registry.example.com"); err == nil || !strings.Contains(err.Error(), "must use https") {
		t.Errorf("http public-url: %v", err)
	}
	for _, publicURL := range []string{"https://registry.example.com", "http://localhost:8077"} {
		if err := ValidateCallbacks(&withLogin, publicURL); err != nil {
			t.Errorf("%s: %v", publicURL, err)
		}
	}
	off := false
	selfOnly := loginIssuer()
	selfOnly.Issuers[0].Login.Redirect, selfOnly.Issuers[0].Login.SelfLogin = &off, true
	if err := ValidateCallbacks(&selfOnly, ""); err != nil {
		t.Errorf("self-login only: %v", err)
	}
}

func TestOAuth2Validate(t *testing.T) {
	cases := map[string]struct {
		change  func(*OAuth2Config)
		wantErr string
	}{
		"no issuer":      {func(c *OAuth2Config) { c.Issuers = nil }, "no issuer configured"},
		"no name":        {func(c *OAuth2Config) { c.Issuers[0].Name = "" }, "name is required"},
		"bad name":       {func(c *OAuth2Config) { c.Issuers[0].Name = "Corp SSO" }, "lowercase letters"},
		"name twice":     {func(c *OAuth2Config) { c.Issuers = append(c.Issuers, c.Issuers[0]) }, "used twice"},
		"issuer twice":   {func(c *OAuth2Config) { c.Issuers = append(c.Issuers, c.Issuers[0]); c.Issuers[1].Name = "other" }, "used by two issuers"},
		"no issuer url":  {func(c *OAuth2Config) { c.Issuers[0].Issuer = "" }, "issuer is required"},
		"no audience":    {func(c *OAuth2Config) { c.Issuers[0].Audience = nil }, "audience"},
		"empty audience": {func(c *OAuth2Config) { c.Issuers[0].Audience = []string{""} }, "audience"},
		"two key sources": {func(c *OAuth2Config) {
			c.Issuers[0].JWKSURL, c.Issuers[0].PublicKeyFile = "https://sso.example.com/keys", "keys.pem"
		}, "exclusive"},
		"http jwks url":     {func(c *OAuth2Config) { c.Issuers[0].JWKSURL = "http://sso.example.com/keys" }, "must use https"},
		"http discovery":    {func(c *OAuth2Config) { c.Issuers[0].Issuer = "http://sso.example.com" }, "must use https"},
		"relative issuer":   {func(c *OAuth2Config) { c.Issuers[0].Issuer = "sso" }, "not an absolute URL"},
		"none algorithm":    {func(c *OAuth2Config) { c.Issuers[0].Algorithms = []string{"none"} }, `"none" is not accepted`},
		"hmac algorithm":    {func(c *OAuth2Config) { c.Issuers[0].Algorithms = []string{"RS256", "HS256"} }, `"HS256" is not accepted`},
		"negative skew":     {func(c *OAuth2Config) { c.ClockSkew = -time.Second }, "cannot be negative"},
		"space in scheme":   {func(c *OAuth2Config) { c.Token = &OAuth2Token{Scheme: "Bearer JWT"} }, "holds a space"},
		"negative maxsize":  {func(c *OAuth2Config) { c.Token = &OAuth2Token{MaxSize: -1} }, "max-size cannot be negative"},
		"empty claim path":  {func(c *OAuth2Config) { c.Issuers[0].RequiredClaims = map[string]string{"": "x"} }, "empty claim path"},
		"bad roles path":    {func(c *OAuth2Config) { c.Issuers[0].Claims.Roles = "realm_access..roles" }, "claims.roles"},
		"bad required path": {func(c *OAuth2Config) { c.Issuers[0].RequiredClaims = map[string]string{`a[b]`: "x"} }, "required-claims"},
	}
	for name, tc := range cases {
		cfg := validOAuth2()
		tc.change(&cfg)
		err := cfg.WithDefaults().Validate()
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.wantErr)
		}
	}

	// Accepted: http towards the loopback, a local key file without network, an issuer that is
	// not a URL when the keys are local.
	for name, change := range map[string]func(*OAuth2Config){
		"http localhost": func(c *OAuth2Config) { c.Issuers[0].Issuer = "http://localhost:8081/realms/test" },
		"http loopback":  func(c *OAuth2Config) { c.Issuers[0].JWKSURL = "http://127.0.0.1:9000/keys" },
		"local keys":     func(c *OAuth2Config) { c.Issuers[0].Issuer, c.Issuers[0].PublicKeyFile = "corp", "keys.pem" },
	} {
		cfg := validOAuth2()
		change(&cfg)
		if err := cfg.WithDefaults().Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
