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
    claims: {scopes: scope, roles: "urn:zitadel:iam:org:project:roles"}
`), &cfg)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ClockSkew != 30*time.Second || cfg.JWKSRefresh != 15*time.Minute || cfg.Token.MaxSize != 8192 ||
		cfg.Issuers[0].Claims.Roles != "urn:zitadel:iam:org:project:roles" {
		t.Errorf("decoded = %+v", cfg)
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
