package oauth2

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"sync"
	"testing"
)

// testKeys are generated once: an RSA key takes a while under -race.
var testKeys = sync.OnceValue(func() map[string]crypto.Signer {
	keys := map[string]crypto.Signer{}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	keys["RSA"] = rsaKey
	for name, curve := range map[string]elliptic.Curve{"P-256": elliptic.P256(), "P-384": elliptic.P384(), "P-521": elliptic.P521()} {
		ecKey, err := ecdsa.GenerateKey(curve, rand.Reader)
		if err != nil {
			panic(err)
		}
		keys[name] = ecKey
	}
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	keys["Ed25519"] = edKey
	return keys
})

// keyFor returns the test key that signs with algorithm.
func keyFor(algorithm string) crypto.Signer {
	switch algorithm[:2] {
	case "RS", "PS":
		return testKeys()["RSA"]
	case "Ed":
		return testKeys()["Ed25519"]
	}
	return testKeys()[map[string]string{"ES256": "P-256", "ES384": "P-384", "ES512": "P-521"}[algorithm]]
}

// signToken returns a compact JWS of claims, signed by key with algorithm; header adds or
// replaces fields of the JOSE header.
func signToken(t *testing.T, algorithm string, key crypto.Signer, header, claims map[string]any) string {
	t.Helper()
	joseHeader := map[string]any{"alg": algorithm, "typ": "JWT"}
	for name, value := range header {
		joseHeader[name] = value
	}
	encode := func(value any) string {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(data)
	}
	signingInput := encode(joseHeader) + "." + encode(claims)
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signBytes(t, algorithm, key, []byte(signingInput)))
}

func signBytes(t *testing.T, algorithm string, key crypto.Signer, input []byte) []byte {
	t.Helper()
	if algorithm == "EdDSA" {
		return ed25519.Sign(key.(ed25519.PrivateKey), input)
	}
	hash := algorithmHashes[algorithm]
	hasher := hash.New()
	hasher.Write(input)
	digest := hasher.Sum(nil)
	var signature []byte
	var err error
	switch algorithm[:2] {
	case "RS":
		signature, err = rsa.SignPKCS1v15(rand.Reader, key.(*rsa.PrivateKey), hash, digest)
	case "PS":
		signature, err = rsa.SignPSS(rand.Reader, key.(*rsa.PrivateKey), hash, digest, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
	default:
		ecKey := key.(*ecdsa.PrivateKey)
		r, s, signErr := ecdsa.Sign(rand.Reader, ecKey, digest)
		size := (ecKey.Curve.Params().BitSize + 7) / 8
		signature = make([]byte, 2*size)
		r.FillBytes(signature[:size])
		s.FillBytes(signature[size:])
		err = signErr
	}
	if err != nil {
		t.Fatal(err)
	}
	return signature
}
