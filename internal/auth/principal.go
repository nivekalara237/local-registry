package auth

// AuthMethod names an authentication mechanism, as written in auth.type.
type AuthMethod string

const (
	AuthMethodToken AuthMethod = "token"
	AuthMethodBasic AuthMethod = "basic"
	AuthMethodJWT   AuthMethod = "jwt"
	AuthMethodOIDC  AuthMethod = "oidc"
	AuthMethodLDAP  AuthMethod = "ldap"
)

// Principal is the authenticated caller of a request.
type Principal struct {
	// Subject identifies the caller in the audit log, such as "basic:alice" or "token:<token id>".
	Subject string
	// Name is a readable name: the user name, or "upload-token".
	Name   string
	Method AuthMethod
	// Scopes are the permissions granted to the caller, as configured (read, publish...).
	Scopes []string
	// TokenID identifies the upload token without revealing it (token method only).
	TokenID string
}

type principalContextKey struct{}
