package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/auth/provider"
)

// authTokenKey is the upload token inside the auth section, the recommended form of upload-token.
const authTokenKey = "auth.token.value"

// authFileKeys are the auth settings: only a configuration file holds them, apart from the
// upload token, which LOCAL_REGISTRY_UPLOAD_TOKEN may also give.
var authFileKeys = []string{"auth.type", authTokenKey, "auth.basic.users", "auth.basic.file",
	"auth.session.enable", "auth.session.idle-timeout", "auth.session.absolute-timeout", "auth.session.max-per-user"}

// authOAuth2Key is the section of the issuers of auth.type oauth2: its keys are checked when the
// section is decoded, as for the users of basic.
const authOAuth2Key = "auth.oauth2"

// authPreparedMethods are the methods not implemented yet: their sections are accepted, with any
// key, so a configuration can be written in advance, but they are not read.
var authPreparedMethods = []string{"oidc", "ldap"}

// isAuthFileKey reports whether key is a setting of the auth section.
func isAuthFileKey(key string) bool {
	if slices.Contains(authFileKeys, key) || key == authOAuth2Key || strings.HasPrefix(key, authOAuth2Key+".") {
		return true
	}
	for _, method := range authPreparedMethods {
		if key == "auth."+method || strings.HasPrefix(key, "auth."+method+".") {
			return true
		}
	}
	return false
}

// loadAuth reads the auth section of the configuration file, with the YAML names of
// auth.AuthConfig: an unknown key, such as password_hash in a user, is an error. ${VAR} is
// expanded in the passwords, in auth.basic.file and in the public-key-file of the issuers; an unset variable is an error.
func loadAuth(v *viper.Viper) (auth.AuthConfig, error) {
	var cfg auth.AuthConfig
	section := v.Get("auth")
	if section == nil {
		return cfg, nil
	}
	data, err := yaml.Marshal(section)
	if err != nil {
		return cfg, usagef("auth: %v", err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return cfg, usagef("auth: %v", err)
	}

	for index := range cfg.Basic.Users {
		user := &cfg.Basic.Users[index]
		password, err := expandPath(user.Password)
		if err != nil {
			return cfg, usagef("auth.basic.users: user %q: password: %v", user.Username, err)
		}
		user.Password = password
	}
	cfg.Type = cfg.Type.Canonical() // auth.type oauth2 is oauth2
	if cfg.Basic.File, err = expandPath(cfg.Basic.File); err != nil {
		return cfg, usagef("auth.basic.file: %v", err)
	}
	if cfg.OAuth2 != nil {
		for index := range cfg.OAuth2.Issuers {
			issuer := &cfg.OAuth2.Issuers[index]
			if issuer.PublicKeyFile, err = expandPath(issuer.PublicKeyFile); err != nil {
				return cfg, usagef("auth.oauth2.issuers: issuer %q: public-key-file: %v", issuer.Name, err)
			}
			if issuer.Login != nil {
				if issuer.Login.ClientSecret, err = expandPath(issuer.Login.ClientSecret); err != nil {
					return cfg, usagef("auth.oauth2.issuers: issuer %q: login.client-secret: %v", issuer.Name, err)
				}
			}
		}
	}
	return cfg, nil
}

// resolveAuthToken merges the two forms of the upload token: LOCAL_REGISTRY_UPLOAD_TOKEN wins,
// as a variable wins over the file; upload-token and auth.token.value in the same file is an
// error. It returns the token and where it comes from ("" when there is none).
func resolveAuthToken(v *viper.Viper, legacyToken, legacySource string, cfg auth.AuthConfig) (token, tokenSource string, err error) {
	fileToken := cfg.Token.Value
	if v.InConfig(tokenKey) && fileToken != "" {
		return "", "", usagef("%s and %s are both set in the configuration file: keep %s", tokenKey, authTokenKey, authTokenKey)
	}
	if _, fromEnv := os.LookupEnv(envName(tokenKey)); fromEnv && legacyToken != "" {
		return legacyToken, legacySource, nil
	}
	if fileToken != "" {
		return fileToken, "config file (" + authTokenKey + ")", nil
	}
	return legacyToken, legacySource, nil
}

// validateAuth checks the auth section by building its authenticators, which reads and checks
// the users of auth.type basic and the issuers of auth.type oauth2 and oidc, then the callbacks
// of the redirect logins against public-url. ldap is refused: not implemented yet.
func validateAuth(a *arguments) error {
	cfg := a.auth
	cfg.Token.Value = a.uploadToken
	if _, err := provider.New(cfg); err != nil {
		return usagef("auth: %v", err)
	}
	if err := auth.ValidateCallbacks(cfg.OAuth2, a.publicURL); err != nil {
		return usagef("auth: %v", err)
	}
	hasCredentials := a.uploadToken != "" || a.generateToken || hasUsers(*a)
	// Nobody could read: a token, generated or not, or users must exist.
	if a.protectReads && !hasCredentials {
		return usagef("anonymous-read=false needs credentials to read with: set %s (or auth.token.value), or auth.type basic, oauth2 or oidc",
			envName(tokenKey))
	}
	session := a.auth.Session
	switch {
	case session.IdleTimeout < 0 || session.AbsoluteTimeout < 0 || session.MaxPerUser < 0:
		return usagef("auth.session: idle-timeout, absolute-timeout and max-per-user cannot be negative")
	case session.Enable && !hasCredentials:
		return usagef("auth.session.enable needs credentials to log in with: set %s (or auth.token.value), or auth.type basic, oauth2 or oidc",
			envName(tokenKey))
	}
	return nil
}

// hasUsers reports whether the writes accept users (auth.type basic, oauth2 or oidc), besides
// the upload token.
func hasUsers(a arguments) bool {
	switch a.auth.Type {
	case auth.AuthMethodBasic, auth.AuthMethodOAuth2, auth.AuthMethodOIDC:
		return true
	}
	return false
}

// warnReadableSecrets warns when a file holding secrets is readable by other users.
func warnReadableSecrets(v *viper.Viper, a arguments, stderr io.Writer) {
	configFile := configPath(v)
	if configFile != "" && (v.InConfig(tokenKey) || v.InConfig(authTokenKey) || v.InConfig("auth.basic.users")) {
		warnIfReadable(stderr, configFile, "holds the upload token or passwords")
	}
	if a.auth.Basic.File != "" {
		warnIfReadable(stderr, a.auth.Basic.File, "holds passwords")
	}
}

func warnIfReadable(stderr io.Writer, file, holds string) {
	if info, err := os.Stat(file); err == nil && info.Mode().Perm()&0o077 != 0 {
		fmt.Fprintf(stderr, "warning: %s %s but is readable by other users (mode %v): chmod 600 %s\n",
			file, holds, info.Mode().Perm(), file)
	}
}

// authRows are the lines of local-registry config for the auth section: never a secret, only
// the method, the user names and the files.
func authRows(v *viper.Viper, a arguments) [][3]string {
	fileOrDefault := func(key string) string {
		if v.InConfig(key) {
			return "config file"
		}
		return "default"
	}
	method := string(a.auth.Type)
	if method == "" {
		method = string(auth.AuthMethodToken)
	}
	rows := [][3]string{{"auth.type", method, fileOrDefault("auth.type")}}
	if a.auth.Type == auth.AuthMethodBasic || len(a.auth.Basic.Users) > 0 || a.auth.Basic.File != "" {
		names := make([]string, 0, len(a.auth.Basic.Users))
		for _, user := range a.auth.Basic.Users {
			names = append(names, user.Username)
		}
		users := "-"
		if len(names) > 0 {
			users = fmt.Sprintf("%d: %s", len(names), strings.Join(names, ", "))
		}
		rows = append(rows,
			[3]string{"auth.basic.users", users, fileOrDefault("auth.basic.users")},
			[3]string{"auth.basic.file", a.auth.Basic.File, fileOrDefault("auth.basic.file")})
	}
	if a.auth.Session.Enable {
		session := a.auth.Session.WithDefaults()
		rows = append(rows,
			[3]string{"auth.session.enable", "true", fileOrDefault("auth.session.enable")},
			[3]string{"auth.session.idle-timeout", session.IdleTimeout.String(), fileOrDefault("auth.session.idle-timeout")},
			[3]string{"auth.session.absolute-timeout", session.AbsoluteTimeout.String(), fileOrDefault("auth.session.absolute-timeout")},
			[3]string{"auth.session.max-per-user", fmt.Sprint(session.MaxPerUser), fileOrDefault("auth.session.max-per-user")})
	}
	rows = append(rows, oauth2Rows(v, a)...)
	for _, method := range authPreparedMethods {
		if v.InConfig("auth." + method) {
			value := "set, not read: not implemented yet"
			if method == "oidc" {
				value = "set, not read: configure the login of an issuer in auth.oauth2.issuers[].login"
			}
			rows = append(rows, [3]string{"auth." + method, value, "config file"})
		}
	}
	return rows
}

// oauth2Rows are the lines of the issuers of auth.type oauth2: their name, issuer, audiences and
// where their keys come from. They hold no secret.
func oauth2Rows(v *viper.Viper, a arguments) [][3]string {
	if a.auth.OAuth2 == nil {
		return nil
	}
	source := "default"
	if v.InConfig(authOAuth2Key) {
		source = "config file"
	}
	cfg := a.auth.OAuth2.WithDefaults()
	rows := [][3]string{
		{"auth.oauth2.clock-skew", cfg.ClockSkew.String(), source},
		{"auth.oauth2.jwks-refresh", cfg.JWKSRefresh.String(), source},
		{"auth.oauth2.token.scheme", cfg.Token.Scheme, source},
	}
	for _, issuer := range cfg.Issuers {
		keys := issuer.KeySource()
		switch keys {
		case "public-key-file":
			keys += " " + issuer.PublicKeyFile
		case "jwks-url":
			keys += " " + issuer.JWKSURL
		}
		value := fmt.Sprintf("%s (audience %s; keys: %s; algorithms %s)",
			issuer.Issuer, strings.Join(issuer.Audience, ", "), keys, strings.Join(issuer.Algorithms, ", "))
		rows = append(rows, [3]string{"auth.oauth2.issuers[" + issuer.Name + "]", value, source})
		if login := issuer.Login; login != nil {
			rows = append(rows, [3]string{"auth.oauth2.issuers[" + issuer.Name + "].login", loginRow(issuer.Name, *login, a.publicURL), source})
		}
	}
	return rows
}

// loginRow describes the login of an issuer: client id, the two modes, scopes, and where the
// issuer sends the browser back after a logout there. Never the secret.
func loginRow(name string, login auth.OIDCLogin, publicURL string) string {
	redirect := "off"
	if login.RedirectEnabled() {
		redirect = "on, callback " + login.CallbackURL(name, publicURL)
	}
	selfLogin := "off"
	if login.SelfLogin {
		selfLogin = "on"
	}
	// The logout at the issuer also needs an end_session_endpoint in its discovery document,
	// known only once the server runs.
	logoutCallback := login.LogoutCallbackURL(name, publicURL)
	if logoutCallback == "" {
		logoutCallback = "none (set public-url or logout-redirect-url)"
	}
	return fmt.Sprintf("client-id %s; redirect %s; self-login %s; scopes %s; logout callback %s",
		login.ClientID, redirect, selfLogin, strings.Join(login.Scopes, " "), logoutCallback)
}
