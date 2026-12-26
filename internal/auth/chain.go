package auth

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
)

// Chain is the set of authenticators a server accepts, at most one per scheme. It picks the
// authenticator from the scheme of the Authorization header instead of trying each in turn.
type Chain []Authenticator

// Enabled reports whether any authentication is configured; without it, writes are disabled.
func (c Chain) Enabled() bool { return len(c) > 0 }

// Challenges returns the WWW-Authenticate values of a 401 answer, one per scheme.
func (c Chain) Challenges() []string {
	challenges := make([]string, 0, len(c))
	for _, authenticator := range c {
		challenges = append(challenges, authenticator.Challenge())
	}
	return challenges
}

// Authenticate returns the caller of req, using the authenticator of its Authorization scheme.
// A header with a scheme the chain does not accept is invalid credentials.
func (c Chain) Authenticate(ctx context.Context, req *http.Request) (*Principal, error) {
	header := req.Header.Get("Authorization")
	if header == "" {
		return nil, ErrMissingCredentials
	}
	scheme, _, _ := strings.Cut(header, " ")
	for _, authenticator := range c {
		if strings.EqualFold(scheme, authenticator.Scheme()) {
			return authenticator.Authenticate(ctx, req)
		}
	}
	accepted := make([]string, 0, len(c))
	for _, authenticator := range c {
		accepted = append(accepted, authenticator.Scheme())
	}
	slog.DebugContext(ctx, "auth: no authenticator for the scheme of the Authorization header", "scheme", scheme, "accepted", accepted)
	return nil, ErrInvalidCredentials
}
