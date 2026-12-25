package endpoints

import (
	"net/http"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/core"
)

// WhoAmI is the answer of GET /whoami: the caller the server authenticated. Never a secret.
type WhoAmI struct {
	// Method is the authentication method: token, basic, oauth2 or oidc (a session opened by an
	// OIDC login).
	Method string `json:"method"`
	// Name is the username, "upload-token", or the name claim of a JWT.
	Name string `json:"name"`
	// Email is the email claim of a JWT.
	Email string `json:"email,omitempty"`
	// Subject is how the audit log and publishedBy name the caller: basic:alice, token:<token id>,
	// oauth2:<issuer>:<sub>.
	Subject string `json:"subject"`
	// Scopes are the permissions of the server granted to the caller (Principal.Permissions):
	// the name stays scopes for the clients that read it.
	Scopes []string `json:"scopes,omitempty"`
	// TokenPermissions and Roles are the permissions (or scopes) and the roles of a JWT, as its
	// issuer wrote them.
	TokenPermissions []string `json:"tokenPermissions,omitempty"`
	Roles            []string `json:"roles,omitempty"`
	// TokenID identifies the upload token (method token only).
	TokenID string `json:"tokenId,omitempty"`
	// CSRFToken is the anti-CSRF token of the login session, given to the browser at the login
	// and by /whoami with the cookie: a write with the cookie sends it in X-CSRF-Token.
	CSRFToken string `json:"csrfToken,omitempty"`
}

// addWhoAmIRoute registers GET /whoami (and HEAD). It always needs credentials, whatever anonymous-read,
// the Authorization header or the session cookie, and changes nothing: a client checks its credentials with it before keeping them. 401 with
// bad credentials, 403 when the server has no authentication.
func (s *uploader) addWhoAmIRoute() {
	// Any authenticated caller may ask who it is, even without the read permission.
	s.checkedRoutes["GET /whoami"] = true
	s.reg.Mux.HandleFunc("GET /whoami", func(w http.ResponseWriter, r *http.Request) {
		r, ok := s.authenticateCaller(w, r)
		if !ok {
			return
		}
		principal, _ := auth.PrincipalFromContext(r.Context())
		w.Header().Set("Cache-Control", "no-store") // the answer depends on the credentials
		caller := whoAmIOf(principal)
		caller.CSRFToken = csrfTokenOf(r)
		core.WriteJSON(w, http.StatusOK, caller)
	})
}

// whoAmIOf describes principal, as GET /whoami and the login answer it.
func whoAmIOf(principal *auth.Principal) WhoAmI {
	return WhoAmI{
		Method:           string(principal.Method),
		Name:             principal.Name,
		Email:            principal.Email,
		Subject:          principal.Subject,
		Scopes:           principal.Permissions,
		TokenPermissions: principal.TokenPermissions,
		Roles:            principal.Roles,
		TokenID:          principal.TokenID,
	}
}
