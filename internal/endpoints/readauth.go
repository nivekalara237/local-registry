package endpoints

import (
	"net/http"
	"slices"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/core"
)

// PublicPaths answer without credentials even when the reads are protected: the probes of
// Docker, Kubernetes and load balancers, how a client may upload and authenticate, and the
// JSON schema of the standard.
var PublicPaths = []string{"/healthz", "/livez", "/capabilities", "/registry/json-schema"}

// protectReads wraps every route so that a request needs credentials holding the read
// permission, except PublicPaths (and the login routes, when login sessions are enabled), and
// the routes that check the caller themselves (see checkedRoutes). A read may use the session
// cookie; a write too, with its anti-CSRF token (see authenticateCaller). A refused request gets 401 and an
// auth_failed audit event, as a refused write; a caller without read gets 403. The write routes authenticate again behind it, which costs a
// comparison.
func (s *uploader) protectReads(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slices.Contains(PublicPaths, r.URL.Path) || (s.loginSessions != nil && r.URL.Path == SessionPath) ||
			(s.oidc != nil && isOIDCRoute(r.URL.Path)) {
			next.ServeHTTP(w, r)
			return
		}
		if !s.authChain.Enabled() {
			// The command line refuses this configuration; a library caller gets a clear answer.
			core.WriteError(w, r, core.Errorf(http.StatusForbidden, "reads are protected but no authentication is configured"))
			return
		}
		r, ok := s.authenticateCaller(w, r)
		if !ok {
			return
		}
		// A write route asks for its own permission (publish...), not for read.
		if _, pattern := s.reg.Mux.Handler(r); !s.checkedRoutes[pattern] && !s.allowed(w, r, auth.PermissionRead) {
			return
		}
		next.ServeHTTP(w, r)
	})
}
