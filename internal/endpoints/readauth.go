package endpoints

import (
	"net/http"
	"slices"

	"github.com/nivekalara237/local-registry/internal/core"
)

// PublicPaths answer without credentials even when the reads are protected: the probes of
// Docker, Kubernetes and load balancers, how a client may upload and authenticate, and the
// JSON schema of the standard.
var PublicPaths = []string{"/healthz", "/livez", "/capabilities", "/registry/json-schema"}

// protectReads wraps every route so that a request needs credentials, except PublicPaths (and
// the login route, when login sessions are enabled). A read may use the session cookie; a
// write needs the Authorization header. A refused request gets 401 and an auth_failed audit
// event, as a refused write. The write routes authenticate again behind it, which costs a
// comparison.
func (s *uploader) protectReads(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slices.Contains(PublicPaths, r.URL.Path) || (s.loginSessions != nil && r.URL.Path == SessionPath) {
			next.ServeHTTP(w, r)
			return
		}
		if !s.authChain.Enabled() {
			// The command line refuses this configuration; a library caller gets a clear answer.
			core.WriteError(w, r, core.Errorf(http.StatusForbidden, "reads are protected but no authentication is configured"))
			return
		}
		r, ok := s.authenticateReader(w, r)
		if !ok {
			return
		}
		next.ServeHTTP(w, r)
	})
}
