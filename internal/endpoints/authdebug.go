package endpoints

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/auth/oauth2"
	"github.com/nivekalara237/local-registry/internal/core"
)

// The functions of this file write, under --debug, the steps of the authentication that a
// developer needs to understand a refusal: which credentials came, which authenticator took
// them, who was recognised, and why a login or a logout failed. They name the caller (subject,
// user name) as the audit log does, but never write a secret: no password, token, code, cookie
// or anti-CSRF token. The audit log keeps the refusals at the info level, as before.

// debugAuthenticated writes that r was authenticated as principal, by via (header, session).
func debugAuthenticated(r *http.Request, principal *auth.Principal, via string) {
	slog.DebugContext(r.Context(), "auth: caller authenticated", "via", via,
		"auth_method", string(principal.Method), "subject", principal.Subject, "permissions", principal.Permissions,
		"method", r.Method, "path", r.URL.Path)
}

// debugRefused writes why the credentials of r were refused: the scheme sent (never the
// value), for a Bearer whether it had the shape of a JWT, the status and the reason.
func debugRefused(r *http.Request, err error) {
	status, message := core.ErrorStatus(err)
	scheme, value, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	attributes := []any{"scheme", scheme, "status", status, "error", message, "reason", refusalReason(err),
		"method", r.Method, "path", r.URL.Path}
	switch {
	case scheme == "":
		attributes[1] = "none"
	case strings.EqualFold(scheme, "Bearer"):
		kind := "opaque (upload token)"
		if oauth2.LooksLikeJWS(strings.TrimSpace(value)) {
			kind = "jwt"
		}
		attributes = append(attributes, "bearer", kind)
	}
	slog.DebugContext(r.Context(), "auth: credentials refused", attributes...)
}

// debugOIDC writes one step of an OIDC login or logout with the issuer issuerName.
func debugOIDC(r *http.Request, step, issuerName string, attributes ...any) {
	slog.DebugContext(r.Context(), "auth: oidc "+step, append([]any{"issuer", issuerName}, attributes...)...)
}

// withoutQuery is address without its query and fragment: the authorization URL carries the
// state, the nonce and the PKCE challenge, which stay out of the logs.
func withoutQuery(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	parsed.User, parsed.RawQuery, parsed.Fragment = nil, "", ""
	return parsed.String()
}

// queryValue returns the parameter name of the query of address, "" when there is none.
func queryValue(address, name string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return parsed.Query().Get(name)
}
