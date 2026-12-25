package oauth2

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strings"
)

// publicKey is one verification key of an issuer.
type publicKey struct {
	// keyID is the kid of the JWK; empty for a key of a PEM file.
	keyID string
	// algorithm is the alg of the JWK, when it names one: the key then signs with it only.
	algorithm string
	key       crypto.PublicKey
}

// fits reports whether the key can check a signature made with algorithm.
func (k publicKey) fits(algorithm string) bool {
	if k.algorithm != "" && k.algorithm != algorithm {
		return false
	}
	switch key := k.key.(type) {
	case *rsa.PublicKey:
		return strings.HasPrefix(algorithm, "RS") || strings.HasPrefix(algorithm, "PS")
	case *ecdsa.PublicKey:
		return algorithmCurves[algorithm] == key.Curve
	case ed25519.PublicKey:
		return algorithm == "EdDSA"
	default:
		return false
	}
}

// jsonWebKey is a JWK (RFC 7517): the fields of the RSA, EC and OKP public keys.
type jsonWebKey struct {
	KeyType   string `json:"kty"`
	KeyID     string `json:"kid"`
	Use       string `json:"use"`
	Algorithm string `json:"alg"`
	// RSA
	Modulus  string `json:"n"`
	Exponent string `json:"e"`
	// EC and OKP
	Curve string `json:"crv"`
	X     string `json:"x"`
	Y     string `json:"y"`
}

// parseJWKS reads a JSON Web Key Set. The keys of another use than sig, of an unknown type or
// that do not parse are skipped: a provider may publish keys this server does not need. A set
// left without any key is an error.
func parseJWKS(data []byte) ([]publicKey, error) {
	var set struct {
		Keys []jsonWebKey `json:"keys"`
	}
	if err := json.Unmarshal(data, &set); err != nil {
		return nil, fmt.Errorf("JWKS: %v", err)
	}
	var keys []publicKey
	var skipped []string
	for _, jwk := range set.Keys {
		if jwk.Use != "" && jwk.Use != "sig" {
			continue
		}
		key, err := parseJWK(jwk)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("kid %q: %v", jwk.KeyID, err))
			continue
		}
		keys = append(keys, publicKey{keyID: jwk.KeyID, algorithm: jwk.Algorithm, key: key})
	}
	if len(keys) == 0 {
		if len(skipped) > 0 {
			return nil, fmt.Errorf("JWKS: no usable signing key (%s)", strings.Join(skipped, "; "))
		}
		return nil, errors.New("JWKS: no signing key")
	}
	return keys, nil
}

// parseJWK returns the public key of jwk: RSA, EC on P-256, P-384 or P-521, or Ed25519.
func parseJWK(jwk jsonWebKey) (crypto.PublicKey, error) {
	decode := func(field, value string) ([]byte, error) {
		data, err := base64.RawURLEncoding.DecodeString(value)
		if err != nil || len(data) == 0 {
			return nil, fmt.Errorf("%s is not base64url", field)
		}
		return data, nil
	}
	switch jwk.KeyType {
	case "RSA":
		modulus, err := decode("n", jwk.Modulus)
		if err != nil {
			return nil, err
		}
		exponent, err := decode("e", jwk.Exponent)
		if err != nil {
			return nil, err
		}
		if len(exponent) > 4 {
			return nil, errors.New("e is too large")
		}
		e := new(big.Int).SetBytes(exponent).Int64()
		if e < 3 || e%2 == 0 {
			return nil, errors.New("e is invalid")
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(modulus), E: int(e)}, nil

	case "EC":
		curve, ok := map[string]elliptic.Curve{"P-256": elliptic.P256(), "P-384": elliptic.P384(), "P-521": elliptic.P521()}[jwk.Curve]
		if !ok {
			return nil, fmt.Errorf("curve %q not supported", jwk.Curve)
		}
		x, err := decode("x", jwk.X)
		if err != nil {
			return nil, err
		}
		y, err := decode("y", jwk.Y)
		if err != nil {
			return nil, err
		}
		size := (curve.Params().BitSize + 7) / 8
		if len(x) != size || len(y) != size {
			return nil, errors.New("x or y has the wrong length")
		}
		// The uncompressed point 0x04||x||y: the parser checks it is on the curve.
		point := append(append([]byte{4}, x...), y...)
		return ecdsa.ParseUncompressedPublicKey(curve, point)

	case "OKP":
		if jwk.Curve != "Ed25519" {
			return nil, fmt.Errorf("curve %q not supported", jwk.Curve)
		}
		x, err := decode("x", jwk.X)
		if err != nil {
			return nil, err
		}
		if len(x) != ed25519.PublicKeySize {
			return nil, errors.New("x has the wrong length")
		}
		return ed25519.PublicKey(x), nil

	default:
		return nil, fmt.Errorf("key type %q not supported", jwk.KeyType)
	}
}

// loadPublicKeyFile reads the PEM public keys of path: PUBLIC KEY (PKIX), RSA PUBLIC KEY
// (PKCS #1) or CERTIFICATE blocks. Other blocks, such as a private key, are an error, so a
// private key copied by mistake is noticed.
func loadPublicKeyFile(path string) ([]publicKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var keys []publicKey
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			break
		}
		var key crypto.PublicKey
		switch block.Type {
		case "PUBLIC KEY":
			key, err = x509.ParsePKIXPublicKey(block.Bytes)
		case "RSA PUBLIC KEY":
			key, err = x509.ParsePKCS1PublicKey(block.Bytes)
		case "CERTIFICATE":
			var certificate *x509.Certificate
			if certificate, err = x509.ParseCertificate(block.Bytes); err == nil {
				key = certificate.PublicKey
			}
		default:
			return nil, fmt.Errorf("%s: block %q is not a public key", path, block.Type)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %v", path, err)
		}
		switch key.(type) {
		case *rsa.PublicKey, *ecdsa.PublicKey, ed25519.PublicKey:
			keys = append(keys, publicKey{key: key})
		default:
			return nil, fmt.Errorf("%s: key type %T not supported", path, key)
		}
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%s: no PEM public key", path)
	}
	return keys, nil
}
