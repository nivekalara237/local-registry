package endpoints

import (
	"net/http"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/core"
)

// WhoAmI is the answer of GET /whoami: the caller the server authenticated. Never a secret.
type WhoAmI struct {
	// Method is the authentication method: token or basic.
	Method string `json:"method"`
	// Name is the user name, or "upload-token".
	Name string `json:"name"`
	// Subject is how the audit log and publishedBy name the caller: basic:alice, token:<token id>.
	Subject string   `json:"subject"`
	Scopes  []string `json:"scopes,omitempty"`
	// TokenID identifies the upload token (method token only).
	TokenID string `json:"tokenId,omitempty"`
}

// addWhoAmIRoute registers GET /whoami (and HEAD). It always needs credentials, whatever anonymous-read,
// the Authorization header or the session cookie, and changes nothing: a client checks its credentials with it before keeping them. 401 with
// bad credentials, 403 when the server has no authentication.
func (s *uploader) addWhoAmIRoute() {
	s.reg.Mux.HandleFunc("GET /whoami", func(w http.ResponseWriter, r *http.Request) {
		r, ok := s.authenticateReader(w, r)
		if !ok {
			return
		}
		principal, _ := auth.PrincipalFromContext(r.Context())
		w.Header().Set("Cache-Control", "no-store") // the answer depends on the credentials
		core.WriteJSON(w, http.StatusOK, whoAmIOf(principal))
	})
}

// whoAmIOf describes principal, as GET /whoami and the login answer it.
func whoAmIOf(principal *auth.Principal) WhoAmI {
	return WhoAmI{
		Method:  string(principal.Method),
		Name:    principal.Name,
		Subject: principal.Subject,
		Scopes:  principal.Scopes,
		TokenID: principal.TokenID,
	}
}
