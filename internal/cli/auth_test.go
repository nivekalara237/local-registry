package cli

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/viper"

	"github.com/nivekalara237/local-registry/internal/auth"
)

// writeSecretFile writes a configuration file only its owner can read.
func writeSecretFile(t *testing.T, path, content string) {
	t.Helper()
	writeFile(t, path, content)
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
}

func encodedPassword(password string) string {
	return base64.StdEncoding.EncodeToString([]byte(password))
}

func TestAuthTokenValue(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	writeSecretFile(t, cfg, "asset-path: "+dir+"\nauth:\n  type: token\n  token:\n    value: from-auth\n")

	r := runCLI(t, "serve", "--config", cfg)
	if r.code != 0 || r.served.uploadToken != "from-auth" || r.served.tokenSource != "config file (auth.token.value)" {
		t.Fatalf("auth.token.value: %+v", r)
	}

	// The variable wins over the file, as for every setting.
	t.Setenv("LOCAL_REGISTRY_UPLOAD_TOKEN", "from-env")
	if r := runCLI(t, "serve", "--config", cfg); r.code != 0 || r.served.uploadToken != "from-env" {
		t.Fatalf("env over auth.token.value: %+v", r)
	}
	os.Unsetenv("LOCAL_REGISTRY_UPLOAD_TOKEN")

	// Both keys in the same file: one must go.
	writeSecretFile(t, cfg, "asset-path: "+dir+"\nupload-token: legacy\nauth:\n  token:\n    value: from-auth\n")
	if r := runCLI(t, "serve", "--config", cfg); r.code != 2 || !strings.Contains(r.stderr, "both set") {
		t.Fatalf("upload-token and auth.token.value: %+v", r)
	}
}

func TestAuthBasicConfig(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	users := filepath.Join(dir, "users.csv")
	writeSecretFile(t, users, "username,password,scopes\nbob,"+encodedPassword("pw-b")+",read\n")
	t.Setenv("ALICE_PASSWORD", encodedPassword("pw-a"))
	cfg := filepath.Join(dir, "config.yaml")
	writeSecretFile(t, cfg, "asset-path: "+dir+`
auth:
  type: basic
  basic:
    file: `+users+`
    users:
      - username: alice
        password: ${ALICE_PASSWORD}
        scopes: read,publish, delete
  ldap:
    url: ldaps://ldap.example.com
  oidc:
    client_id: local-registry
`)

	r := runCLI(t, "config", "--config", cfg)
	if r.code != 0 {
		t.Fatalf("config: code %d, stderr %s", r.code, r.stderr)
	}
	for _, want := range []string{"auth.type", "basic", "auth.basic.users", "1: alice", "auth.basic.file", users,
		"auth.ldap", "not implemented yet", "auth.oidc"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("config output lacks %q:\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, encodedPassword("pw-a")) || strings.Contains(r.stdout, encodedPassword("pw-b")) {
		t.Fatal("config printed a password")
	}

	// The users and the scopes are loaded as written.
	a, err := loadAuthFile(t, cfg)
	if err != nil {
		t.Fatal(err)
	}
	alice := a.Basic.Users[0]
	if alice.Password != encodedPassword("pw-a") || strings.Join(alice.Scopes, ",") != "read,publish,delete" {
		t.Errorf("alice = %+v", alice)
	}

	// serve applies basic: the users reach the upload routes, and upload is not disabled.
	r = runCLI(t, "serve", "--config", cfg)
	if r.code != 0 || r.served.auth.Type != auth.AuthMethodBasic || len(r.served.auth.Basic.Users) != 1 ||
		strings.Contains(r.stderr, "upload is disabled") {
		t.Fatalf("serve with basic: %+v", r)
	}
}

// loadAuthFile reads the auth section of the configuration file cfg, as loadConfig does.
func loadAuthFile(t *testing.T, cfg string) (auth.AuthConfig, error) {
	t.Helper()
	v := viper.New()
	v.SetConfigFile(cfg)
	v.SetConfigType("yaml")
	if err := v.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	return loadAuth(v)
}

func TestAuthConfigErrors(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	const secret = "c2VjcmV0" // never in an error message
	cases := map[string]struct{ auth, wantErr string }{
		"unknown method":      {"  type: kerberos\n", "kerberos"},
		"jwt without issuers": {"  type: jwt\n", "auth.type oauth2 needs auth.oauth2.issuers"},
		"basic without users": {"  type: basic\n", "no user configured"},
		"old password key":    {"  type: basic\n  basic:\n    users:\n      - {username: a, password_hash: " + secret + "}\n", "password_hash"},
		"not base64":          {"  type: basic\n  basic:\n    users:\n      - {username: a, password: not-base64!}\n", "not standard base64"},
		"unset variable":      {"  type: basic\n  basic:\n    users:\n      - {username: a, password: \"${NOT_SET_ANYWHERE}\"}\n", "NOT_SET_ANYWHERE is not set"},
		"unknown auth key":    {"  tpye: basic\n", "unknown setting"},
		"auth.jwt removed":    {"  jwt:\n    issuer: https://identity.example.com\n", "unknown setting"},
		"missing users file":  {"  type: basic\n  basic:\n    file: " + filepath.Join(dir, "absent.csv") + "\n", "users file"},
	}
	for name, tc := range cases {
		writeSecretFile(t, cfg, "asset-path: "+dir+"\nauth:\n"+tc.auth)
		r := runCLI(t, "config", "--config", cfg)
		if r.code != 2 || !strings.Contains(r.stderr, tc.wantErr) {
			t.Errorf("%s: code %d, stderr %q, want %q", name, r.code, r.stderr, tc.wantErr)
		}
		if strings.Contains(r.stderr, secret) {
			t.Errorf("%s: the error reveals the password: %s", name, r.stderr)
		}
	}
}

func TestAuthSecretsFilesWarning(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	users := filepath.Join(dir, "users.yaml")
	writeFile(t, users, "- {username: bob, password: "+encodedPassword("pw")+"}\n")
	if err := os.Chmod(users, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.yaml")
	writeFile(t, cfg, "asset-path: "+dir+"\nauth:\n  type: basic\n  basic:\n    file: "+users+"\n    users:\n      - {username: alice, password: "+encodedPassword("pw")+"}\n")
	if err := os.Chmod(cfg, 0o644); err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, "config", "--config", cfg)
	if r.code != 0 || strings.Count(r.stderr, "chmod 600") != 2 {
		t.Fatalf("want a warning for each readable file: code %d, stderr %s", r.code, r.stderr)
	}
}

func TestAnonymousRead(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()

	// Default: anonymous reads, as before.
	r := runCLI(t, "serve", "--asset-path", dir)
	if r.code != 0 || r.served.protectReads {
		t.Fatalf("default: %+v", r)
	}

	// Nobody could read without any credentials configured.
	if r := runCLI(t, "serve", "--asset-path", dir, "--anonymous-read=false"); r.code != 2 || !strings.Contains(r.stderr, "anonymous-read=false needs credentials") {
		t.Fatalf("no credentials: %+v", r)
	}

	// A token, configured or generated, is enough.
	t.Setenv("LOCAL_REGISTRY_UPLOAD_TOKEN", "from-env")
	if r := runCLI(t, "serve", "--asset-path", dir, "--anonymous-read=false"); r.code != 0 || !r.served.protectReads {
		t.Fatalf("with a token: %+v", r)
	}
	os.Unsetenv("LOCAL_REGISTRY_UPLOAD_TOKEN")
	if r := runCLI(t, "serve", "--asset-path", dir, "--anonymous-read=false", "--disable-generate-token=false"); r.code != 0 || !r.served.protectReads {
		t.Fatalf("with a generated token: %+v", r)
	}

	t.Setenv("LOCAL_REGISTRY_ANONYMOUS_READ", "false")
	t.Setenv("LOCAL_REGISTRY_UPLOAD_TOKEN", "from-env")
	r = runCLI(t, "config", "--asset-path", dir)
	if r.code != 0 || !strings.Contains(r.stdout, "anonymous-read") || !strings.Contains(r.stdout, "env LOCAL_REGISTRY_ANONYMOUS_READ") {
		t.Fatalf("config: %+v", r)
	}
}

func TestAuthSession(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	users := "  type: basic\n  basic:\n    users:\n      - {username: alice, password: " + encodedPassword("pw") + "}\n"

	writeSecretFile(t, cfg, "asset-path: "+dir+"\nauth:\n"+users+"  session:\n    enable: true\n    idle-timeout: 30m\n")
	r := runCLI(t, "config", "--config", cfg)
	for _, want := range []string{"auth.session.idle-timeout", "30m0s", "auth.session.absolute-timeout", "24h0m0s", "auth.session.max-per-user"} {
		if r.code != 0 || !strings.Contains(r.stdout, want) {
			t.Errorf("config: code %d, want %q in\n%s%s", r.code, want, r.stdout, r.stderr)
		}
	}
	r = runCLI(t, "serve", "--config", cfg)
	if r.code != 0 || !r.served.auth.Session.Enable || r.served.auth.Session.IdleTimeout != 30*time.Minute {
		t.Fatalf("serve: code %d, session %+v, stderr %s", r.code, r.served.auth.Session, r.stderr)
	}

	cases := map[string]struct{ auth, wantErr string }{
		"negative timeout": {users + "  session:\n    enable: true\n    idle-timeout: -1m\n", "cannot be negative"},
		"no credentials":   {"  session:\n    enable: true\n", "auth.session.enable needs credentials"},
		"unknown key":      {users + "  session:\n    enabled: true\n", "unknown setting"},
	}
	for name, tc := range cases {
		writeSecretFile(t, cfg, "asset-path: "+dir+"\nauth:\n"+tc.auth)
		r := runCLI(t, "config", "--config", cfg)
		if r.code != 2 || !strings.Contains(r.stderr, tc.wantErr) {
			t.Errorf("%s: code %d, stderr %q, want %q", name, r.code, r.stderr, tc.wantErr)
		}
	}
}

// oauth2Issuer is a valid auth.oauth2 section, indented inside auth.
const oauth2Issuer = `  oauth2:
    clock-skew: 30s
    issuers:
      - name: corp-sso
        issuer: https://sso.example.com/realms/main
        audience: [local-registry]
        claims: {name: preferred_username, roles: realm_access.roles, permissions: scope}
        permissions:
          read: {any-token: true}
          publish: {roles: [lr-publishers], permissions: [lr-publish]}
          delete: {roles: lr-admins}
      - name: github-ci
        issuer: https://token.actions.githubusercontent.com
        audience: [https://registry.example.com]
        algorithms: [RS256]
        required-claims: {repository_owner: my-org}
`

// oidcIssuer is an auth section of type oidc, with the login of one issuer; its client secret
// comes from LR_TEST_CLIENT_SECRET.
const oidcIssuer = `auth:
  type: oidc
  session: {enable: true}
  oauth2:
    issuers:
      - name: keycloak
        issuer: https://keycloak.example.com/realms/main
        audience: [local-registry]
        login:
          client-id: local-registry
          client-secret: ${LR_TEST_CLIENT_SECRET}
          self-login: true
`

func TestAuthOIDC(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	const secret = "kc-client-secret-for-tests"
	t.Setenv("LR_TEST_CLIENT_SECRET", secret)

	writeSecretFile(t, cfg, "asset-path: "+dir+"\npublic-url: https://registry.example.com\n"+oidcIssuer)
	r := runCLI(t, "config", "--config", cfg)
	for _, want := range []string{"auth.oauth2.issuers[keycloak].login", "client-id local-registry",
		"redirect on, callback https://registry.example.com/auth/oidc/keycloak/callback", "self-login on", "scopes openid email profile",
		"logout callback https://registry.example.com/auth/oidc/keycloak/logout/callback"} {
		if r.code != 0 || !strings.Contains(r.stdout, want) {
			t.Errorf("config: code %d, want %q in\n%s%s", r.code, want, r.stdout, r.stderr)
		}
	}
	if strings.Contains(r.stdout+r.stderr, secret) {
		t.Fatal("config printed the client secret")
	}
	a, err := loadAuthFile(t, cfg)
	if err != nil || a.OAuth2.Issuers[0].Login.ClientSecret != secret {
		t.Fatalf("client-secret not expanded: %v", err)
	}
	r = runCLI(t, "serve", "--config", cfg, "--anonymous-read=false")
	if r.code != 0 || r.served.auth.Type != auth.AuthMethodOIDC || strings.Contains(r.stderr, "upload is disabled") {
		t.Fatalf("serve with oidc: code %d, stderr %s", r.code, r.stderr)
	}

	cases := map[string]struct{ content, wantErr string }{
		"no public-url": {oidcIssuer, "needs public-url or redirect-url"},
		"no sessions": {"public-url: https://registry.example.com\n" + strings.Replace(oidcIssuer, "  session: {enable: true}\n", "", 1),
			"auth.session.enable"},
		"login with oauth2": {"public-url: https://registry.example.com\n" + strings.Replace(oidcIssuer, "type: oidc", "type: oauth2", 1),
			"read with auth.type oidc only"},
		"unset secret": {"public-url: https://registry.example.com\n" + strings.Replace(oidcIssuer, "LR_TEST_CLIENT_SECRET", "LR_NOT_SET_ANYWHERE", 1),
			"LR_NOT_SET_ANYWHERE is not set"},
	}
	for name, tc := range cases {
		writeSecretFile(t, cfg, "asset-path: "+dir+"\n"+tc.content)
		r := runCLI(t, "config", "--config", cfg)
		if r.code != 2 || !strings.Contains(r.stderr, tc.wantErr) || strings.Contains(r.stderr, secret) {
			t.Errorf("%s: code %d, stderr %q, want %q", name, r.code, r.stderr, tc.wantErr)
		}
	}
}

func TestAuthOAuth2(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")

	// Without auth.type oauth2 the section is read and shown, with its defaults.
	writeSecretFile(t, cfg, "asset-path: "+dir+"\nauth:\n"+oauth2Issuer)
	r := runCLI(t, "config", "--config", cfg)
	for _, want := range []string{"auth.oauth2.clock-skew", "30s", "auth.oauth2.jwks-refresh", "1h0m0s",
		"auth.oauth2.token.scheme", "Bearer", "auth.oauth2.issuers[corp-sso]", "https://sso.example.com/realms/main",
		"keys: discovery", "auth.oauth2.issuers[github-ci]", "algorithms RS256"} {
		if r.code != 0 || !strings.Contains(r.stdout, want) {
			t.Errorf("config: code %d, want %q in\n%s%s", r.code, want, r.stdout, r.stderr)
		}
	}
	a, err := loadAuthFile(t, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if a.OAuth2.ClockSkew != 30*time.Second || a.OAuth2.Issuers[0].Claims.Roles != "realm_access.roles" ||
		a.OAuth2.Issuers[0].Claims.Permissions != "scope" || !a.OAuth2.Issuers[0].Permissions.Read.AnyToken ||
		a.OAuth2.Issuers[0].Permissions.Publish.Roles[0] != "lr-publishers" || a.OAuth2.Issuers[0].Permissions.Publish.Permissions[0] != "lr-publish" ||
		!slices.Equal(a.OAuth2.Issuers[0].Permissions.Delete.Roles, auth.Scopes{"lr-admins"}) {
		t.Errorf("auth.oauth2 = %+v", a.OAuth2)
	}

	// ${VAR} is expanded in public-key-file.
	t.Setenv("LR_KEYS_DIR", dir)
	writeSecretFile(t, cfg, "asset-path: "+dir+`
auth:
  oauth2:
    issuers:
      - {name: offline, issuer: corp, audience: [lr], public-key-file: "${LR_KEYS_DIR}/keys.pem"}
`)
	if a, err := loadAuthFile(t, cfg); err != nil || a.OAuth2.Issuers[0].PublicKeyFile != dir+"/keys.pem" {
		t.Errorf("public-key-file: %v, %+v", err, a.OAuth2)
	}

	// auth.type oauth2 is served, with the upload token beside it, and counts as credentials for
	// anonymous-read=false.
	writeSecretFile(t, cfg, "asset-path: "+dir+"\nauth:\n  type: oauth2\n"+oauth2Issuer)
	r = runCLI(t, "serve", "--config", cfg, "--anonymous-read=false")
	if r.code != 0 || r.served.auth.Type != auth.AuthMethodOAuth2 || strings.Contains(r.stderr, "upload is disabled") {
		t.Fatalf("serve with oauth2: code %d, stderr %s", r.code, r.stderr)
	}
	// jwt is another name for oauth2.
	writeSecretFile(t, cfg, "asset-path: "+dir+"\nauth:\n  type: jwt\n"+oauth2Issuer)
	r = runCLI(t, "serve", "--config", cfg)
	if r.code != 0 || r.served.auth.Type != auth.AuthMethodOAuth2 {
		t.Fatalf("serve with the alias jwt: code %d, stderr %s", r.code, r.stderr)
	}

	cases := map[string]struct{ auth, wantErr string }{
		"unknown key":         {"  type: oauth2\n  oauth2:\n    issuers:\n      - {name: a, isuer: x}\n", "isuer"},
		"no audience":         {"  type: oauth2\n  oauth2:\n    issuers:\n      - {name: a, issuer: https://a.example.com}\n", "audience"},
		"hmac refused":        {"  type: oauth2\n  oauth2:\n    issuers:\n      - {name: a, issuer: https://a.example.com, audience: [lr], algorithms: [HS256]}\n", `"HS256" is not accepted`},
		"unknown permission":  {"  type: oauth2\n  oauth2:\n    issuers:\n      - {name: a, issuer: https://a.example.com, audience: [lr], permissions: {pubish: {any-token: true}}}\n", "pubish"},
		"old required-scopes": {"  type: oauth2\n  oauth2:\n    issuers:\n      - {name: a, issuer: https://a.example.com, audience: [lr], permissions: {publish: {required-scopes: [x]}}}\n", "required-scopes"},
		"grants nothing":      {"  type: oauth2\n  oauth2:\n    issuers:\n      - {name: a, issuer: https://a.example.com, audience: [lr], permissions: {publish: {}}}\n", "permissions.publish: set any-token"},
		"basic typo":          {"  type: basic\n  basic:\n    users:\n      - {username: alice, password: cGFzcw==, scopes: [read, pubish]}\n", `unknown permission "pubish"`},
		"http jwks url":       {"  type: oauth2\n  oauth2:\n    issuers:\n      - {name: a, issuer: https://a.example.com, audience: [lr], jwks-url: http://a.example.com/keys}\n", "must use https"},
	}
	for name, tc := range cases {
		writeSecretFile(t, cfg, "asset-path: "+dir+"\nauth:\n"+tc.auth)
		r := runCLI(t, "config", "--config", cfg)
		if r.code != 2 || !strings.Contains(r.stderr, tc.wantErr) {
			t.Errorf("%s: code %d, stderr %q, want %q", name, r.code, r.stderr, tc.wantErr)
		}
	}
}
