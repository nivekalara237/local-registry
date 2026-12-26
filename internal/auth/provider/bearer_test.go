package provider

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
)

// jwtConfig returns an auth.type oauth2 configuration whose issuer key is in a PEM file, and the
// private key that signs its tokens.
func jwtConfig(t *testing.T, scheme string) (auth.AuthConfig, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "keys.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := auth.AuthConfig{Type: auth.AuthMethodOAuth2, OAuth2: &auth.OAuth2Config{
		Issuers: []auth.Issuer{{Name: "corp", Issuer: "corp", Audience: []string{"lr"}, PublicKeyFile: path}},
	}}
	if scheme != "" {
		cfg.OAuth2.Token = &auth.OAuth2Token{Scheme: scheme}
	}
	return cfg, key
}

// signES256 returns a JWT of claims signed by key.
func signES256(t *testing.T, key *ecdsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	encode := func(value any) string {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(data)
	}
	input := encode(map[string]string{"alg": "ES256", "typ": "JWT"}) + "." + encode(claims)
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return input + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func authenticateWith(chain auth.Chain, header string) (*auth.Principal, error) {
	request := httptest.NewRequest("GET", "/whoami", nil)
	request.Header.Set("Authorization", header)
	return chain.Authenticate(request.Context(), request)
}

func TestJWTChain(t *testing.T) {
	const uploadToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cfg, key := jwtConfig(t, "")
	jwt := signES256(t, key, map[string]any{"iss": "corp", "aud": "lr", "sub": "alice", "exp": time.Now().Add(time.Minute).Unix()})

	// JWTs only.
	chain, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := schemes(chain); len(got) != 1 || got[0] != "Bearer" {
		t.Fatalf("schemes = %q", got)
	}
	if principal, err := authenticateWith(chain, "Bearer "+jwt); err != nil || principal.Subject != "oauth2:corp:alice" {
		t.Errorf("jwt only: %v", err)
	}
	if _, err := authenticateWith(chain, "Bearer "+uploadToken); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("upload token without one configured: %v", err)
	}

	// JWTs and the upload token share Bearer: one challenge, each value to its authenticator.
	cfg.Token.Value = uploadToken
	chain, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := chain.Challenges(); len(got) != 1 || got[0] != "Bearer" {
		t.Fatalf("challenges = %q", got)
	}
	if principal, err := authenticateWith(chain, "Bearer "+jwt); err != nil || principal.Method != auth.AuthMethodOAuth2 {
		t.Errorf("jwt beside the token: %v", err)
	}
	if principal, err := authenticateWith(chain, "Bearer "+uploadToken); err != nil || principal.Method != auth.AuthMethodToken {
		t.Errorf("upload token beside the jwt: %v", err)
	}
	for _, header := range []string{"Bearer wrong", "Bearer " + jwt[:len(jwt)-4] + "AAAA", "Basic YTpi"} {
		if _, err := authenticateWith(chain, header); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Errorf("%.20s…: err = %v", header, err)
		}
	}

	// Another scheme for the JWTs: two authenticators, two challenges.
	cfg, key = jwtConfig(t, "JWT")
	cfg.Token.Value = uploadToken
	chain, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(schemes(chain), ","); got != "JWT,Bearer" {
		t.Fatalf("schemes = %q", got)
	}
	jwt = signES256(t, key, map[string]any{"iss": "corp", "aud": "lr", "sub": "ci", "exp": time.Now().Add(time.Minute).Unix()})
	if _, err := authenticateWith(chain, "JWT "+jwt); err != nil {
		t.Errorf("JWT scheme: %v", err)
	}
	if _, err := authenticateWith(chain, "Bearer "+uploadToken); err != nil {
		t.Errorf("token beside the JWT scheme: %v", err)
	}
}
