package auth

import "time"

// AuthMethod names an authentication mechanism, as written in auth.type.
type AuthMethod string

const (
	AuthMethodToken  AuthMethod = "token"
	AuthMethodBasic  AuthMethod = "basic"
	AuthMethodOAuth2 AuthMethod = "oauth2"
	AuthMethodOIDC   AuthMethod = "oidc"
	AuthMethodLDAP   AuthMethod = "ldap"
	// AuthMethodJWT is another name for AuthMethodOAuth2 in auth.type (see Canonical).
	AuthMethodJWT AuthMethod = "jwt"
)

// Canonical returns the method that method names: AuthMethodOAuth2 for its alias jwt, method
// itself otherwise.
func (method AuthMethod) Canonical() AuthMethod {
	if method == AuthMethodJWT {
		return AuthMethodOAuth2
	}
	return method
}

// Principal is the authenticated caller of a request.
type Principal struct {
	// Subject identifies the caller in the audit log, such as "basic:alice" or "token:<token id>".
	Subject string
	// Name is a readable name: the user name, or "upload-token".
	Name string
	// Email is the email of the caller, when its JWT holds one (oauth2 method only).
	Email  string
	Method AuthMethod
	// Permissions are the permissions of the server granted to the caller (read, publish...):
	// all of them for the upload token, the scopes of a Basic user, or what auth.oauth2
	// permissions grants to a JWT. The routes check them (see Allows).
	Permissions []Permission
	// TokenPermissions and Roles are the permissions (or scopes) and the roles of a JWT, as
	// the issuer wrote them (oauth2 method only); they only lead to Permissions through
	// auth.oauth2 permissions.
	TokenPermissions []string
	Roles            []string
	// TokenID identifies the upload token without revealing it (token method only).
	TokenID string
	// ExpiresAt is when the credentials end: the exp of a JWT. Zero for the methods whose
	// credentials do not expire. A login session never outlives it.
	ExpiresAt time.Time
}

type principalContextKey struct{}
