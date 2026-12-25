package oauth2

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"

	"github.com/nivekalara237/local-registry/internal/auth"
)

// Failure is why a token was refused. Its reason goes to the audit log, never to the client,
// and never holds the token. It is invalid credentials for the chain.
type Failure struct {
	Reason string
}

func (f *Failure) Error() string { return "invalid token: " + f.Reason }

// RefusalReason gives the reason to auth.RefusalReason.
func (f *Failure) RefusalReason() string { return f.Reason }

// Unwrap makes a refused token an auth.ErrInvalidCredentials.
func (f *Failure) Unwrap() error { return auth.ErrInvalidCredentials }

func refuse(reason string) error { return &Failure{Reason: reason} }

// joseHeader is the header of a JWS: the fields the verification reads.
type joseHeader struct {
	Algorithm string `json:"alg"`
	KeyID     string `json:"kid"`
	Type      string `json:"typ"`
	// Critical lists extensions the verifier must understand: none is supported.
	Critical []string `json:"crit"`
}

// compactJWS is a JWS in compact form, header.payload.signature, decoded but not verified.
type compactJWS struct {
	header joseHeader
	// payload is the JSON of the claims, not trusted before the signature is checked.
	payload []byte
	// signingInput is the signed text: the two first segments, as received.
	signingInput []byte
	signature    []byte
}

// LooksLikeJWS reports whether value has the shape of a compact JWS: three base64url segments
// whose first is a JSON object with an alg. An upload token, without dots, never has it.
func LooksLikeJWS(value string) bool {
	segments := strings.Split(value, ".")
	if len(segments) != 3 {
		return false
	}
	headerJSON, err := base64.RawURLEncoding.DecodeString(segments[0])
	if err != nil {
		return false
	}
	var header joseHeader
	return json.Unmarshal(headerJSON, &header) == nil && header.Algorithm != ""
}

// parseCompactJWS decodes token and checks its header: alg among allowed, typ JWT or at+jwt
// (or absent), no crit. The signature and the claims are checked afterwards.
func parseCompactJWS(token string, allowed []string) (*compactJWS, error) {
	segments := strings.Split(token, ".")
	if len(segments) != 3 {
		return nil, refuse("malformed: not a compact JWS")
	}
	headerJSON, err := base64.RawURLEncoding.DecodeString(segments[0])
	if err != nil {
		return nil, refuse("malformed header encoding")
	}
	payload, err := base64.RawURLEncoding.DecodeString(segments[1])
	if err != nil {
		return nil, refuse("malformed payload encoding")
	}
	signature, err := base64.RawURLEncoding.DecodeString(segments[2])
	if err != nil || len(signature) == 0 {
		return nil, refuse("malformed signature encoding")
	}

	var header joseHeader
	if err := json.Unmarshal(headerJSON, &header); err != nil {
		return nil, refuse("malformed header")
	}
	if !slices.Contains(allowed, header.Algorithm) {
		return nil, refuse("algorithm " + quoteReason(header.Algorithm) + " not allowed")
	}
	switch strings.TrimPrefix(strings.ToLower(header.Type), "application/") {
	case "", "jwt", "at+jwt":
	default:
		return nil, refuse("type " + quoteReason(header.Type) + " is not a JWT")
	}
	if header.Critical != nil {
		return nil, refuse("crit header not supported")
	}
	if !json.Valid(payload) || !bytes.HasPrefix(bytes.TrimSpace(payload), []byte("{")) {
		return nil, refuse("malformed payload")
	}
	return &compactJWS{
		header:       header,
		payload:      payload,
		signingInput: []byte(segments[0] + "." + segments[1]),
		signature:    signature,
	}, nil
}

// quoteReason quotes a header value for a reason, cut short so a crafted token cannot flood
// the audit log.
func quoteReason(value string) string {
	const longest = 32
	if len(value) > longest {
		value = value[:longest] + "…"
	}
	return `"` + value + `"`
}
