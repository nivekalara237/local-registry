package auth

import (
	"encoding/json"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// AuthConfig is the auth section of the configuration file.
type AuthConfig struct {
	// Type is the authentication method; empty means token.
	Type  AuthMethod  `json:"type,omitempty" yaml:"type,omitempty"`
	Token TokenConfig `json:"token,omitzero" yaml:"token,omitempty"`
	Basic BasicConfig `json:"basic,omitzero" yaml:"basic,omitempty"`
	// The settings of the methods not implemented yet are accepted, so a configuration can be
	// prepared in advance, but they are not read.
	JWT  map[string]any `json:"jwt,omitempty" yaml:"jwt,omitempty"`
	OIDC map[string]any `json:"oidc,omitempty" yaml:"oidc,omitempty"`
	LDAP map[string]any `json:"ldap,omitempty" yaml:"ldap,omitempty"`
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
	Scopes   Scopes `json:"scopes,omitempty" yaml:"scopes,omitempty"`
}

// Scopes is a list of permissions. In a file it is either a list or a comma-separated string
// ("read, publish"); spaces and empty items are dropped.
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
