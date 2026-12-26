package oauth2

import (
	"context"
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
)

// toJWK returns the public JWK of key, with keyID as kid.
func toJWK(t *testing.T, keyID string, key crypto.PublicKey) map[string]any {
	t.Helper()
	encode := base64.RawURLEncoding.EncodeToString
	switch typed := key.(type) {
	case *rsa.PublicKey:
		return map[string]any{"kty": "RSA", "kid": keyID, "use": "sig", "n": encode(typed.N.Bytes()),
			"e": encode(big.NewInt(int64(typed.E)).Bytes())}
	case *ecdsa.PublicKey:
		point, err := typed.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		size := (len(point) - 1) / 2
		return map[string]any{"kty": "EC", "kid": keyID, "crv": typed.Curve.Params().Name,
			"x": encode(point[1 : 1+size]), "y": encode(point[1+size:])}
	case ed25519.PublicKey:
		return map[string]any{"kty": "OKP", "kid": keyID, "crv": "Ed25519", "x": encode(typed)}
	}
	t.Fatalf("key type %T", key)
	return nil
}

// fakeProvider is an identity provider: a discovery document and a JWKS it can change, stop
// serving, and whose requests it counts.
type fakeProvider struct {
	server   *httptest.Server
	mutex    sync.Mutex
	jwks     []map[string]any
	down     atomic.Bool
	requests atomic.Int32
	// issuerInDocument replaces the issuer the discovery document names, when set.
	issuerInDocument string
	// gate, when set, holds every answer until it is closed.
	gate chan struct{}
	// endSession, when set, is the end_session_endpoint of the discovery document.
	endSession string
}

func newFakeProvider(t *testing.T) *fakeProvider {
	provider := &fakeProvider{}
	provider.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provider.requests.Add(1)
		if provider.gate != nil {
			<-provider.gate
		}
		if provider.down.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		provider.mutex.Lock()
		defer provider.mutex.Unlock()
		switch r.URL.Path {
		case "/realms/main/.well-known/openid-configuration":
			issuer := provider.issuerInDocument
			if issuer == "" {
				issuer = provider.issuer()
			}
			document := map[string]string{"issuer": issuer, "jwks_uri": provider.server.URL + "/keys",
				"authorization_endpoint": provider.server.URL + "/authorize", "token_endpoint": provider.server.URL + "/token"}
			if provider.endSession != "" {
				document["end_session_endpoint"] = provider.endSession
			}
			_ = json.NewEncoder(w).Encode(document)
		case "/keys":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": provider.jwks})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(provider.server.Close)
	return provider
}

func (p *fakeProvider) issuer() string { return p.server.URL + "/realms/main" }

func (p *fakeProvider) setKeys(keys ...map[string]any) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.jwks = keys
}

// keysOf returns the key store of an issuer served by provider, on a clock the test moves.
func keysOf(t *testing.T, provider *fakeProvider, clock *time.Time) *issuerKeys {
	t.Helper()
	keys, err := newIssuerKeys(auth.Issuer{Name: "corp", Issuer: provider.issuer()}, time.Hour, newKeyClient())
	if err != nil {
		t.Fatal(err)
	}
	keys.now = func() time.Time { return *clock }
	return keys
}

func TestKeysDiscoveryAndRotation(t *testing.T) {
	provider := newFakeProvider(t)
	provider.setKeys(toJWK(t, "k1", keyFor("ES256").Public()), toJWK(t, "rsa", keyFor("RS256").Public()))
	clock := time.Unix(1_800_000_000, 0)
	keys := keysOf(t, provider, &clock)
	ctx := context.Background()

	// The first token fetches the keys: discovery, then the JWKS.
	key, err := keys.find(ctx, "k1", "ES256")
	if err != nil || key.keyID != "k1" {
		t.Fatalf("find k1: %v", err)
	}
	if got := provider.requests.Load(); got != 2 {
		t.Errorf("requests = %d, want 2 (discovery and JWKS)", got)
	}
	// Known kid: no request. A kid that does not fit the algorithm is refused.
	if _, err := keys.find(ctx, "rsa", "PS256"); err != nil {
		t.Errorf("find rsa for PS256: %v", err)
	}
	if _, err := keys.find(ctx, "k1", "RS256"); !strings.Contains(reasonOf(err), "unknown key id") {
		t.Errorf("k1 for RS256: %v", err)
	}

	// The provider rotates its keys: an unknown kid fetches them again, once per minute.
	provider.setKeys(toJWK(t, "k2", keyFor("ES256").Public()))
	if _, err := keys.find(ctx, "k2", "ES256"); !strings.Contains(reasonOf(err), "unknown key id") {
		t.Errorf("k2 before a minute: %v", err)
	}
	before := provider.requests.Load()
	for range 10 {
		_, _ = keys.find(ctx, "forged", "ES256")
	}
	if provider.requests.Load() != before {
		t.Error("unknown kids hammered the provider")
	}
	clock = clock.Add(forcedRefreshInterval)
	if _, err := keys.find(ctx, "k2", "ES256"); err != nil {
		t.Errorf("k2 after a minute: %v", err)
	}
	if got := provider.requests.Load() - before; got != 1 {
		t.Errorf("requests of the refresh = %d, want 1 (the JWKS, discovery kept)", got)
	}
	if _, err := keys.find(ctx, "k1", "ES256"); err == nil {
		t.Error("k1 still accepted after rotation")
	}
}

func TestKeysConcurrentFirstTokens(t *testing.T) {
	provider := newFakeProvider(t)
	provider.setKeys(toJWK(t, "k1", keyFor("ES256").Public()))
	provider.gate = make(chan struct{})
	clock := time.Unix(1_800_000_000, 0)
	keys := keysOf(t, provider, &clock)

	// Tokens arrive together while the keys are not there: one request fetches, the others wait
	// for that fetch and use its keys instead of being refused.
	const callers = 8
	errs := make(chan error, callers)
	for range callers {
		go func() {
			_, err := keys.find(context.Background(), "k1", "ES256")
			errs <- err
		}()
	}
	time.Sleep(50 * time.Millisecond) // let the callers queue behind the first fetch
	close(provider.gate)
	for range callers {
		if err := <-errs; err != nil {
			t.Errorf("concurrent caller: %v", err)
		}
	}
	if got := provider.requests.Load(); got != 2 {
		t.Errorf("requests = %d, want 2 (one discovery, one JWKS)", got)
	}
}

func TestKeysRediscoverAfterFailure(t *testing.T) {
	provider := newFakeProvider(t)
	provider.setKeys(toJWK(t, "k1", keyFor("ES256").Public()))
	clock := time.Unix(1_800_000_000, 0)
	keys := keysOf(t, provider, &clock)
	ctx := context.Background()
	if err := keys.fetch(ctx); err != nil || keys.discoveredURL == "" {
		t.Fatalf("first fetch: %v", err)
	}
	provider.down.Store(true)
	if err := keys.fetch(ctx); err == nil {
		t.Fatal("fetch while down: want an error")
	}
	if keys.discoveredURL != "" {
		t.Error("jwks_uri kept after a failed read of the JWKS")
	}
	provider.down.Store(false)
	before := provider.requests.Load()
	if err := keys.fetch(ctx); err != nil {
		t.Fatalf("back up: %v", err)
	}
	if got := provider.requests.Load() - before; got != 2 {
		t.Errorf("requests = %d, want 2 (discovery again, then the JWKS)", got)
	}
}

func TestKeysProviderDown(t *testing.T) {
	provider := newFakeProvider(t)
	provider.setKeys(toJWK(t, "k1", keyFor("ES256").Public()))
	provider.down.Store(true)
	clock := time.Unix(1_800_000_000, 0)
	keys := keysOf(t, provider, &clock)
	ctx := context.Background()

	// Down at start: refused, without an error that stops anything.
	if _, err := keys.find(ctx, "k1", "ES256"); !strings.Contains(reasonOf(err), "unavailable") {
		t.Fatalf("down: %v", err)
	}
	// Back up: the next try, a minute later, gets the keys.
	provider.down.Store(false)
	clock = clock.Add(forcedRefreshInterval)
	if _, err := keys.find(ctx, "k1", "ES256"); err != nil {
		t.Fatalf("back up: %v", err)
	}
	// Down again: the keys already fetched are kept.
	provider.down.Store(true)
	if err := keys.fetch(ctx); err == nil {
		t.Fatal("fetch while down: want an error")
	}
	if _, err := keys.find(ctx, "k1", "ES256"); err != nil {
		t.Errorf("kept keys: %v", err)
	}
}

func TestKeysDiscoveryErrors(t *testing.T) {
	ctx := context.Background()
	provider := newFakeProvider(t)
	provider.setKeys(toJWK(t, "k1", keyFor("ES256").Public()))
	clock := time.Unix(1_800_000_000, 0)

	provider.issuerInDocument = "https://attacker.example.com/realms/main"
	if err := keysOf(t, provider, &clock).fetch(ctx); err == nil || !strings.Contains(err.Error(), "names issuer") {
		t.Errorf("other issuer in the document: %v", err)
	}
	provider.issuerInDocument = ""

	provider.setKeys(map[string]any{"kty": "oct", "kid": "hmac", "k": "c2VjcmV0"},
		map[string]any{"kty": "RSA", "kid": "enc", "use": "enc", "n": "AQAB", "e": "AQAB"})
	if err := keysOf(t, provider, &clock).fetch(ctx); err == nil || !strings.Contains(err.Error(), "no usable signing key") {
		t.Errorf("only unusable keys: %v", err)
	}
}

func TestKeysRun(t *testing.T) {
	provider := newFakeProvider(t)
	provider.setKeys(toJWK(t, "k1", keyFor("EdDSA").Public()))
	keys, err := newIssuerKeys(auth.Issuer{Name: "corp", Issuer: provider.issuer(), JWKSURL: provider.server.URL + "/keys"},
		time.Hour, newKeyClient())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { keys.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := keys.pick("k1", "EdDSA"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Run did not fetch the keys")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if provider.requests.Load() != 1 {
		t.Errorf("requests = %d, want 1 (jwks-url, no discovery)", provider.requests.Load())
	}
	cancel()
	<-done
}

func TestKeyWithoutKid(t *testing.T) {
	keys := &issuerKeys{fromFile: true, keys: []publicKey{
		{key: keyFor("RS256").Public()}, {key: keyFor("ES256").Public()}, {key: keyFor("ES384").Public()},
	}}
	if key, err := keys.find(context.Background(), "", "ES384"); err != nil || key.key != keyFor("ES384").Public() {
		t.Errorf("only key for ES384: %v", err)
	}
	keys.keys = append(keys.keys, publicKey{key: keyFor("RS256").Public()})
	if _, err := keys.find(context.Background(), "", "RS256"); !strings.Contains(reasonOf(err), "several keys") {
		t.Errorf("two RSA keys without kid: %v", err)
	}
	// A JWK naming its alg signs with it only.
	keys.keys = []publicKey{{keyID: "k", algorithm: "PS256", key: keyFor("RS256").Public()}}
	if _, err := keys.find(context.Background(), "k", "RS256"); err == nil {
		t.Error("PS256 key used for RS256")
	}
}

func TestPublicKeyFile(t *testing.T) {
	dir := t.TempDir()
	var content []byte
	for _, algorithm := range []string{"RS256", "ES256", "EdDSA"} {
		der, err := x509.MarshalPKIXPublicKey(keyFor(algorithm).Public())
		if err != nil {
			t.Fatal(err)
		}
		content = append(content, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})...)
	}
	content = append(content, pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY",
		Bytes: x509.MarshalPKCS1PublicKey(&keyFor("RS256").(*rsa.PrivateKey).PublicKey)})...)
	path := filepath.Join(dir, "keys.pem")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	keys, err := newIssuerKeys(auth.Issuer{Name: "offline", Issuer: "corp", PublicKeyFile: path}, time.Hour, nil)
	if err != nil || len(keys.keys) != 4 {
		t.Fatalf("load: %v, %d keys", err, len(keys.keys))
	}
	if _, err := keys.find(context.Background(), "", "EdDSA"); err != nil {
		t.Errorf("EdDSA from the file: %v", err)
	}

	privateDER, err := x509.MarshalPKCS8PrivateKey(keyFor("ES256"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"private key": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER}),
		"not PEM":     []byte("hello"),
		"bad DER":     pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("x")}),
	} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := newIssuerKeys(auth.Issuer{Name: "offline", PublicKeyFile: path}, time.Hour, nil); err == nil ||
			!strings.Contains(err.Error(), "public-key-file") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := newIssuerKeys(auth.Issuer{Name: "offline", PublicKeyFile: filepath.Join(dir, "absent.pem")}, time.Hour, nil); err == nil {
		t.Error("missing file: want an error")
	}
}

func TestParseJWK(t *testing.T) {
	for _, algorithm := range []string{"RS256", "ES256", "ES384", "ES512", "EdDSA"} {
		jwk := toJWK(t, "k", keyFor(algorithm).Public())
		data, _ := json.Marshal(map[string]any{"keys": []any{jwk}})
		keys, err := parseJWKS(data)
		if err != nil || len(keys) != 1 || !keys[0].fits(algorithm) {
			t.Errorf("%s: %v", algorithm, err)
		}
	}
	ecJWK := toJWK(t, "k", keyFor("ES256").Public())
	offCurve := map[string]any{}
	for name, value := range ecJWK {
		offCurve[name] = value
	}
	offCurve["y"] = offCurve["x"] // a point that is not on the curve
	for name, jwk := range map[string]map[string]any{
		"point off the curve": offCurve,
		"unknown curve":       {"kty": "EC", "crv": "secp256k1", "x": "AA", "y": "AA"},
		"even exponent":       {"kty": "RSA", "n": "AQAB", "e": "Ag"},
		"short ed25519":       {"kty": "OKP", "crv": "Ed25519", "x": "AQAB"},
		"symmetric key":       {"kty": "oct", "k": "c2VjcmV0"},
		"modulus not base64":  {"kty": "RSA", "n": "!!", "e": "AQAB"},
		"exponent missing":    {"kty": "RSA", "n": "AQAB"},
		"exponent too large":  {"kty": "RSA", "n": "AQAB", "e": "AQIDBAU"},
		"x not base64":        {"kty": "EC", "crv": "P-256", "x": "!!", "y": "AA"},
		"y not base64":        {"kty": "EC", "crv": "P-256", "x": "AA", "y": "!!"},
		"wrong point length":  {"kty": "EC", "crv": "P-256", "x": "AA", "y": "AA"},
		"X25519 curve":        {"kty": "OKP", "crv": "X25519", "x": "AA"},
		"ed25519 not base64":  {"kty": "OKP", "crv": "Ed25519", "x": "!!"},
	} {
		data, _ := json.Marshal(map[string]any{"keys": []any{jwk}})
		if _, err := parseJWKS(data); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

// TestParseJWKSWithoutKey checks that a JWKS that is not JSON, or without any signing key, is
// an error, and that a key of an unknown type fits no algorithm.
func TestParseJWKSWithoutKey(t *testing.T) {
	for name, data := range map[string]string{
		"not JSON":        "{",
		"no key":          `{"keys": []}`,
		"encryption only": `{"keys": [{"kty": "RSA", "use": "enc", "n": "AQAB", "e": "AQAB"}]}`,
	} {
		if _, err := parseJWKS([]byte(data)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if (publicKey{key: "not a key"}).fits("RS256") {
		t.Error("a key of an unknown type fits RS256")
	}
}

// TestPublicKeyFileCertificate checks that a certificate gives its public key, and that a PEM
// public key of a type that cannot sign (X25519) is refused.
func TestPublicKeyFileCertificate(t *testing.T) {
	signer := keyFor("ES256")
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	certificate, err := x509.CreateCertificate(rand.Reader, template, template, signer.Public(), signer)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "keys.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate}), 0o600); err != nil {
		t.Fatal(err)
	}
	keys, err := loadPublicKeyFile(path)
	if err != nil || len(keys) != 1 || !keys[0].fits("ES256") {
		t.Fatalf("certificate: %v, %v", keys, err)
	}

	exchangeKey, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(exchangeKey.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadPublicKeyFile(path); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Errorf("X25519 key: err = %v", err)
	}
}

// TestKeysDocumentErrors checks the discovery documents and answers that give no keys and no
// login endpoints: invalid JSON, a missing or plain-http address, an answer cut short, too
// large, or redirecting forever.
func TestKeysDocumentErrors(t *testing.T) {
	var document atomic.Value // the discovery document served, with ISSUER for the server address
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_, _ = w.Write([]byte(strings.ReplaceAll(document.Load().(string), "ISSUER", "http://"+r.Host)))
		case "/truncated":
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte("{"))
		case "/large":
			_, _ = w.Write([]byte(strings.Repeat(" ", maxKeyDocumentSize+1)))
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		}
	}))
	defer server.Close()
	newKeys := func() *issuerKeys {
		return &issuerKeys{name: "test", issuer: server.URL, client: newKeyClient(), now: time.Now}
	}

	for name, tc := range map[string]struct{ document, want string }{
		"not JSON":         {`{`, "discovery:"},
		"no jwks_uri":      {`{"issuer": "ISSUER"}`, "no jwks_uri"},
		"jwks_uri in http": {`{"issuer": "ISSUER", "jwks_uri": "http://idp.example.com/keys"}`, "jwks_uri"},
	} {
		document.Store(tc.document)
		if _, err := newKeys().discover(context.Background()); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("discover, %s: err = %v, want %q", name, err, tc.want)
		}
	}
	for name, tc := range map[string]struct{ document, want string }{
		"no token_endpoint": {`{"issuer": "ISSUER", "authorization_endpoint": "ISSUER/auth"}`, "no authorization_endpoint or token_endpoint"},
		"authorization in http": {`{"issuer": "ISSUER", "authorization_endpoint": "http://idp.example.com/auth", "token_endpoint": "ISSUER/token"}`,
			"authorization_endpoint:"},
		"token in http": {`{"issuer": "ISSUER", "authorization_endpoint": "ISSUER/auth", "token_endpoint": "http://idp.example.com/token"}`,
			"token_endpoint:"},
	} {
		document.Store(tc.document)
		if _, err := newKeys().loginEndpoints(context.Background()); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("loginEndpoints, %s: err = %v, want %q", name, err, tc.want)
		}
	}
	for name, tc := range map[string]struct{ address, want string }{
		"invalid address": {"http://bad host/keys", "invalid"},
		"cut short":       {server.URL + "/truncated", "GET"},
		"too large":       {server.URL + "/large", "larger than"},
		"redirect loop":   {server.URL + "/loop", "too many redirects"},
	} {
		if _, err := newKeys().get(context.Background(), "jwks", tc.address); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("get, %s: err = %v, want %q", name, err, tc.want)
		}
	}
}

// TestKeysPickAndRun checks the refusal when no key fits the algorithm, and that Run returns at
// once for a key file, and when its context ends after a failed fetch.
func TestKeysPickAndRun(t *testing.T) {
	keys := &issuerKeys{keys: []publicKey{{keyID: "r", key: keyFor("RS256").Public()}}}
	if _, err := keys.pick("", "ES256"); !strings.Contains(reasonOf(err), "no key fits ES256") {
		t.Errorf("pick: err = %v", err)
	}

	(&issuerKeys{fromFile: true}).Run(context.Background()) // returns: nothing to fetch

	unreachable := httptest.NewServer(http.NotFoundHandler())
	unreachable.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() {
		(&issuerKeys{name: "down", issuer: unreachable.URL, client: newKeyClient(), now: time.Now}).Run(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run does not return when its context ends")
	}
}

func TestKeyClientRefusesDowngrade(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://idp.example.com/keys", http.StatusFound)
	}))
	defer plain.Close()
	keys := &issuerKeys{client: newKeyClient()}
	if _, err := keys.get(context.Background(), "jwks", plain.URL); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("redirect to http: %v", err)
	}
}
