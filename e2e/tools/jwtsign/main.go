// Command jwtsign plays an identity provider for the end-to-end tests of auth.type oauth2: it
// makes an ES256 key pair, and signs JWTs with it. Test use only.
//
//	jwtsign keygen <dir>
//	    writes <dir>/issuer-key.pem (private, mode 600) and <dir>/issuer.pem (public, for
//	    auth.oauth2 issuers[].public-key-file)
//	jwtsign sign -key <dir>/issuer-key.pem [-ttl 5m] '<claims as JSON>'
//	    prints a JWT of the claims, with iat now and exp now + ttl (a negative ttl gives an
//	    expired token)
package main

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
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "jwtsign:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: jwtsign keygen <dir> | jwtsign sign -key <file> [-ttl 5m] '<claims>'")
	}
	switch args[0] {
	case "keygen":
		if len(args) != 2 {
			return errors.New("usage: jwtsign keygen <dir>")
		}
		return keygen(args[1])
	case "sign":
		flags := flag.NewFlagSet("sign", flag.ContinueOnError)
		keyFile := flags.String("key", "", "private key written by keygen")
		ttl := flags.Duration("ttl", 5*time.Minute, "lifetime of the token; negative for an expired one")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if *keyFile == "" || flags.NArg() != 1 {
			return errors.New("usage: jwtsign sign -key <file> [-ttl 5m] '<claims>'")
		}
		token, err := sign(*keyFile, *ttl, flags.Arg(0))
		if err != nil {
			return err
		}
		fmt.Println(token)
		return nil
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

// keygen writes a new ES256 key pair in dir.
func keygen(dir string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "issuer-key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "issuer.pem"), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public}), 0o644)
}

// sign returns the JWT of claimsJSON signed with the key of keyFile, valid for ttl.
func sign(keyFile string, ttl time.Duration, claimsJSON string) (string, error) {
	data, err := os.ReadFile(keyFile)
	if err != nil {
		return "", err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return "", fmt.Errorf("%s: not PEM", keyFile)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return "", err
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return "", fmt.Errorf("%s: not an ECDSA key", keyFile)
	}

	var claims map[string]any
	if err := json.Unmarshal([]byte(claimsJSON), &claims); err != nil {
		return "", fmt.Errorf("claims: %v", err)
	}
	now := time.Now()
	claims["iat"] = now.Unix()
	claims["exp"] = now.Add(ttl).Unix()

	encode := func(value any) (string, error) {
		raw, err := json.Marshal(value)
		return base64.RawURLEncoding.EncodeToString(raw), err
	}
	header, err := encode(map[string]string{"alg": "ES256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	payload, err := encode(claims)
	if err != nil {
		return "", err
	}
	signingInput := header + "." + payload
	digest := sha256.Sum256([]byte(signingInput))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	// JOSE writes an ES256 signature as r||s, 32 bytes each.
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}
