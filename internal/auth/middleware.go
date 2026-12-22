package auth

import (
	"net/http"
)

// AuthenticationMiddleware lets through the requests chain authenticates, with their Principal
// in the request context. Without any authenticator it answers 403; with bad or missing
// credentials, 401 and one WWW-Authenticate challenge per accepted scheme.
// The registry routes do not use it yet: they still call their own token check.
func AuthenticationMiddleware(chain Chain) func(handler http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			if !chain.Enabled() {
				http.Error(rw, "Forbidden: no authentication configured", http.StatusForbidden)
				return
			}
			principal, err := chain.Authenticate(req.Context(), req)
			if err != nil {
				for _, challenge := range chain.Challenges() {
					rw.Header().Add("WWW-Authenticate", challenge)
				}
				http.Error(rw, "Unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(rw, req.WithContext(WithPrincipal(req.Context(), principal)))
		})
	}
}
