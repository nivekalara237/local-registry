package auth

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// AuthConfig is the auth section of the configuration file.
type AuthConfig struct {
	// Type is the authentication method; empty means token.
	Type  AuthMethod  `json:"type,omitempty" yaml:"type,omitempty"`
	Token TokenConfig `json:"token,omitzero" yaml:"token,omitempty"`
	Basic BasicConfig `json:"basic,omitzero" yaml:"basic,omitempty"`
	// Session lets a browser log in once and read with a cookie (off by default).
	Session SessionConfig `json:"session,omitzero" yaml:"session,omitempty"`
	// OAuth2 lists the issuers whose JWTs auth.type oauth2 accepts.
	OAuth2 *OAuth2Config `json:"oauth2,omitempty" yaml:"oauth2,omitempty"`
	// The settings of the methods not implemented yet are accepted, so a configuration can be
	// prepared in advance, but they are not read.
	OIDC map[string]any `json:"oidc,omitempty" yaml:"oidc,omitempty"`
	LDAP map[string]any `json:"ldap,omitempty" yaml:"ldap,omitempty"`
}

// Default limits of the login sessions, when SessionConfig leaves them at zero.
const (
	DefaultSessionIdleTimeout     = time.Hour
	DefaultSessionAbsoluteTimeout = 24 * time.Hour
	DefaultSessionMaxPerUser      = 10
)

// SessionConfig is auth.session: login sessions of the web interface. A browser logs in once
// with its credentials and then reads with an HttpOnly cookie; the cookie never authenticates
// a write. The sessions are kept in memory: a restart logs everybody out.
type SessionConfig struct {
	Enable bool `json:"enable,omitempty" yaml:"enable,omitempty"`
	// IdleTimeout ends a session unused for that long.
	IdleTimeout time.Duration `json:"idle-timeout,omitempty" yaml:"idle-timeout,omitempty"`
	// AbsoluteTimeout ends a session that long after the login, however active.
	AbsoluteTimeout time.Duration `json:"absolute-timeout,omitempty" yaml:"absolute-timeout,omitempty"`
	// MaxPerUser caps the sessions of one caller; a new login drops the oldest beyond it.
	MaxPerUser int `json:"max-per-user,omitempty" yaml:"max-per-user,omitempty"`
}

// WithDefaults replaces the zero limits by their defaults.
func (cfg SessionConfig) WithDefaults() SessionConfig {
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = DefaultSessionIdleTimeout
	}
	if cfg.AbsoluteTimeout <= 0 {
		cfg.AbsoluteTimeout = DefaultSessionAbsoluteTimeout
	}
	if cfg.MaxPerUser <= 0 {
		cfg.MaxPerUser = DefaultSessionMaxPerUser
	}
	return cfg
}

// TokenConfig holds the upload token (auth.type token, or alongside basic).
type TokenConfig struct {
	Value string `json:"value,omitempty" yaml:"value,omitempty"`
}

// BasicConfig lists the users of auth.type basic, inline and/or in a file.
type BasicConfig struct {
	Users []BasicUser `json:"users,omitempty" yaml:"users,omitempty"`
	// File is a CSV, JSON or YAML file of users, chosen by its extension.
	File string `json:"file,omitempty" yaml:"file,omitempty"`
}

// BasicUser is one user of auth.type basic.
type BasicUser struct {
	Username string `json:"username" yaml:"username"`
	// Password is the password encoded in standard base64, with padding:
	// printf '%s' 'the-password' | base64. It is an encoding, not a hash.
	Password string `json:"password" yaml:"password"`
	// Scopes are the permissions of the user (read, publish, delete, update-product); without
	// them, the user may only read. Permissions is another name for it: set one of the two.
	Scopes      Scopes `json:"scopes,omitempty" yaml:"scopes,omitempty"`
	Permissions Scopes `json:"permissions,omitempty" yaml:"permissions,omitempty"`
}

// GrantedPermissions are the permissions of the user: its scopes (or permissions), else
// DefaultPermissions.
func (user BasicUser) GrantedPermissions() []Permission {
	granted := slices.Concat(user.Scopes, user.Permissions)
	if len(granted) == 0 {
		return slices.Clone(DefaultPermissions)
	}
	return granted
}

// Scopes is a list of names: the permissions of a Basic user, or the roles and permissions of
// an auth.oauth2 permissions entry. In a file it is either a list or a comma-separated string
// ("read, publish", or a single "lr-publishers"); spaces and empty items are dropped.
type Scopes []string

// ParseScopes splits a comma-separated list of scopes.
func ParseScopes(list string) Scopes {
	var scopes Scopes
	for item := range strings.SplitSeq(list, ",") {
		if item = strings.TrimSpace(item); item != "" {
			scopes = append(scopes, item)
		}
	}
	return scopes
}

// UnmarshalYAML accepts a list or a comma-separated string.
func (s *Scopes) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		*s = ParseScopes(node.Value)
		return nil
	case yaml.SequenceNode:
		var items []string
		if err := node.Decode(&items); err != nil {
			return err
		}
		*s = ParseScopes(strings.Join(items, ","))
		return nil
	default:
		return fmt.Errorf("line %d: scopes must be a list or a comma-separated string", node.Line)
	}
}

// UnmarshalJSON accepts a list or a comma-separated string.
func (s *Scopes) UnmarshalJSON(data []byte) error {
	var list string
	if err := json.Unmarshal(data, &list); err == nil {
		*s = ParseScopes(list)
		return nil
	}
	var items []string
	if err := json.Unmarshal(data, &items); err != nil {
		return fmt.Errorf("scopes must be a list or a comma-separated string")
	}
	*s = ParseScopes(strings.Join(items, ","))
	return nil
}
