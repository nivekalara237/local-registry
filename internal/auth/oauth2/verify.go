package oauth2

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"math/big"

	// The hashes of the RS, PS and ES algorithms register themselves with crypto.
	_ "crypto/sha256"
	_ "crypto/sha512"
)

// minRSAKeyBits is the smallest RSA key accepted, as RFC 7518 requires.
const minRSAKeyBits = 2048

// algorithmHashes are the hash of each RS, PS and ES algorithm.
var algorithmHashes = map[string]crypto.Hash{
	"RS256": crypto.SHA256, "RS384": crypto.SHA384, "RS512": crypto.SHA512,
	"PS256": crypto.SHA256, "PS384": crypto.SHA384, "PS512": crypto.SHA512,
	"ES256": crypto.SHA256, "ES384": crypto.SHA384, "ES512": crypto.SHA512,
}

// algorithmCurves are the curve each ES algorithm signs with.
var algorithmCurves = map[string]elliptic.Curve{
	"ES256": elliptic.P256(), "ES384": elliptic.P384(), "ES512": elliptic.P521(),
}

// verifySignature checks that signature is the signature of signingInput by key with
// algorithm. The key type must match the algorithm: an RSA key never checks an ES signature.
func verifySignature(algorithm string, key crypto.PublicKey, signingInput, signature []byte) error {
	if algorithm == "EdDSA" {
		edKey, ok := key.(ed25519.PublicKey)
		if !ok {
			return refuse("key type does not match algorithm EdDSA")
		}
		if !ed25519.Verify(edKey, signingInput, signature) {
			return refuse("bad signature")
		}
		return nil
	}

	hash, known := algorithmHashes[algorithm]
	if !known {
		return refuse("algorithm " + quoteReason(algorithm) + " not supported")
	}
	hasher := hash.New()
	hasher.Write(signingInput)
	digest := hasher.Sum(nil)

	switch algorithm[:2] {
	case "RS", "PS":
		rsaKey, ok := key.(*rsa.PublicKey)
		if !ok {
			return refuse("key type does not match algorithm " + algorithm)
		}
		if rsaKey.N.BitLen() < minRSAKeyBits {
			return refuse("RSA key shorter than 2048 bits")
		}
		var err error
		if algorithm[:2] == "RS" {
			err = rsa.VerifyPKCS1v15(rsaKey, hash, digest, signature)
		} else {
			err = rsa.VerifyPSS(rsaKey, hash, digest, signature, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
		}
		if err != nil {
			return refuse("bad signature")
		}
		return nil

	default: // ES
		ecKey, ok := key.(*ecdsa.PublicKey)
		if !ok || ecKey.Curve != algorithmCurves[algorithm] {
			return refuse("key type does not match algorithm " + algorithm)
		}
		// JOSE writes the signature as r||s, each on the byte size of the curve (RFC 7518 §3.4).
		size := (ecKey.Curve.Params().BitSize + 7) / 8
		if len(signature) != 2*size {
			return refuse("bad signature")
		}
		r := new(big.Int).SetBytes(signature[:size])
		s := new(big.Int).SetBytes(signature[size:])
		if !ecdsa.Verify(ecKey, digest, r, s) {
			return refuse("bad signature")
		}
		return nil
	}
}
