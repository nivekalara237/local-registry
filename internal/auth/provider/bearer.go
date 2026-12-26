package provider

import (
	"context"
	"net/http"
	"strings"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/auth/oauth2"
)

// bearerSwitch shares the Bearer scheme between the JWTs and the upload token, as a chain holds
// one authenticator per scheme. A value with the shape of a JWT goes to jwt; any other value
// to the upload token, which never has that shape (no dot in it).
type bearerSwitch struct {
	jwt         *oauth2.OAuth2Authenticator
	uploadToken auth.Authenticator
}

// Scheme implements auth.Authenticator.
func (b bearerSwitch) Scheme() string { return b.jwt.Scheme() }

// Challenge implements auth.Authenticator: one Bearer challenge for both.
func (b bearerSwitch) Challenge() string { return b.jwt.Challenge() }

// Authenticate hands request to the authenticator of its Bearer value.
func (b bearerSwitch) Authenticate(ctx context.Context, request *http.Request) (*auth.Principal, error) {
	_, value, _ := strings.Cut(request.Header.Get("Authorization"), " ")
	if oauth2.LooksLikeJWS(strings.TrimSpace(value)) {
		return b.jwt.Authenticate(ctx, request)
	}
	return b.uploadToken.Authenticate(ctx, request)
}

// Run keeps the keys of the JWT issuers up to date until ctx ends.
func (b bearerSwitch) Run(ctx context.Context) { b.jwt.Run(ctx) }
