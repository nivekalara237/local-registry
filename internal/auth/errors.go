package auth

import "errors"

var (
	ErrMissingCredentials = errors.New("missing credentials")
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrUnsupportedMethod  = errors.New("unsupported authentication method")
)

// RefusalReason returns why an authenticator refused credentials, for the audit log, when its
// error tells it (a JWT: "expired", "audience mismatch"...); "" otherwise. Never sent to the
// client, never a secret.
func RefusalReason(err error) string {
	var refusal interface{ RefusalReason() string }
	if errors.As(err, &refusal) {
		return refusal.RefusalReason()
	}
	return ""
}
