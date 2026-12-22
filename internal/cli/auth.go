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

// authPreparedMethods are the methods not implemented yet: their sections are accepted, with any
// key, so a configuration can be written in advance, but they are not read.
var authPreparedMethods = []string{"jwt", "oidc", "ldap"}

// isAuthFileKey reports whether key is a setting of the auth section.
func isAuthFileKey(key string) bool {
	if slices.Contains(authFileKeys, key) {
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
// expanded in the passwords and in auth.basic.file; an unset variable is an error.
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
	if cfg.Basic.File, err = expandPath(cfg.Basic.File); err != nil {
		return cfg, usagef("auth.basic.file: %v", err)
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
// the users of auth.type basic. jwt, oidc and ldap are refused: not implemented yet.
func validateAuth(a *arguments) error {
	cfg := a.auth
	cfg.Token.Value = a.uploadToken
	if _, err := provider.New(cfg); err != nil {
		return usagef("auth: %v", err)
	}
	hasCredentials := a.uploadToken != "" || a.generateToken || hasUsers(*a)
	// Nobody could read: a token, generated or not, or users must exist.
	if a.protectReads && !hasCredentials {
		return usagef("anonymous-read=false needs credentials to read with: set %s (or auth.token.value), or auth.type basic",
			envName(tokenKey))
	}
	session := a.auth.Session
	switch {
	case session.IdleTimeout < 0 || session.AbsoluteTimeout < 0 || session.MaxPerUser < 0:
		return usagef("auth.session: idle-timeout, absolute-timeout and max-per-user cannot be negative")
	case session.Enable && !hasCredentials:
		return usagef("auth.session.enable needs credentials to log in with: set %s (or auth.token.value), or auth.type basic",
			envName(tokenKey))
	}
	return nil
}

// hasUsers reports whether the writes accept users (auth.type basic), besides the upload token.
func hasUsers(a arguments) bool {
	return a.auth.Type == auth.AuthMethodBasic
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
	for _, method := range authPreparedMethods {
		if v.InConfig("auth." + method) {
			rows = append(rows, [3]string{"auth." + method, "set, not read: not implemented yet", "config file"})
		}
	}
	return rows
}
