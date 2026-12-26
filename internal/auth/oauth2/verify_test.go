package oauth2

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
)

// reasonOf returns the reason of a refusal, or "" when err is not a Failure.
func reasonOf(err error) string {
	var failure *Failure
	if errors.As(err, &failure) {
		return failure.Reason
	}
	return ""
}

func TestSignatureEveryAlgorithm(t *testing.T) {
	claims := map[string]any{"iss": "https://sso.example.com", "sub": "alice"}
	for _, algorithm := range auth.SupportedOAuth2Algorithms {
		key := keyFor(algorithm)
		token := signToken(t, algorithm, key, nil, claims)
		jws, err := parseCompactJWS(token, auth.SupportedOAuth2Algorithms)
		if err != nil {
			t.Fatalf("%s: parse: %v", algorithm, err)
		}
		if err := verifySignature(algorithm, key.Public(), jws.signingInput, jws.signature); err != nil {
			t.Errorf("%s: valid signature refused: %v", algorithm, err)
		}

		// One byte changed in the payload: the signature no longer matches.
		segments := strings.Split(token, ".")
		payload, _ := base64.RawURLEncoding.DecodeString(segments[1])
		payload[len(payload)-2] ^= 1
		tampered := segments[0] + "." + base64.RawURLEncoding.EncodeToString(payload) + "." + segments[2]
		jws, err = parseCompactJWS(tampered, auth.SupportedOAuth2Algorithms)
		if err == nil {
			err = verifySignature(algorithm, key.Public(), jws.signingInput, jws.signature)
		}
		if !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Errorf("%s: tampered token: err = %v", algorithm, err)
		}
	}
}

func TestSignatureKeyMismatch(t *testing.T) {
	input, signature := []byte("a.b"), []byte("signature")
	cases := map[string]struct {
		algorithm string
		key       any
	}{
		"RSA key for ES256":     {"ES256", keyFor("RS256").Public()},
		"P-384 key for ES256":   {"ES256", keyFor("ES384").Public()},
		"EC key for RS256":      {"RS256", keyFor("ES256").Public()},
		"RSA key for EdDSA":     {"EdDSA", keyFor("RS256").Public()},
		"unsupported algorithm": {"HS256", keyFor("RS256").Public()},
	}
	for name, tc := range cases {
		err := verifySignature(tc.algorithm, tc.key, input, signature)
		if reason := reasonOf(err); !strings.Contains(reason, "match") && !strings.Contains(reason, "not supported") {
			t.Errorf("%s: err = %v", name, err)
		}
	}

	small, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifySignature("RS256", &small.PublicKey, input, signature); !strings.Contains(reasonOf(err), "2048") {
		t.Errorf("RSA 1024: err = %v", err)
	}
}

func TestParseCompactJWS(t *testing.T) {
	key := keyFor("ES256")
	claims := map[string]any{"sub": "alice"}
	allowed := []string{"ES256"}
	cases := map[string]struct {
		token  string
		reason string
	}{
		"two segments":     {"a.b", "not a compact JWS"},
		"bad header":       {"%%%.e30.c2ln", "header encoding"},
		"padded payload":   {"eyJhbGciOiJFUzI1NiJ9.e30=.c2ln", "payload encoding"},
		"empty signature":  {"eyJhbGciOiJFUzI1NiJ9.e30.", "signature encoding"},
		"header not json":  {base64.RawURLEncoding.EncodeToString([]byte("alg")) + ".e30.c2ln", "malformed header"},
		"payload an array": {"eyJhbGciOiJFUzI1NiJ9." + base64.RawURLEncoding.EncodeToString([]byte("[1]")) + ".c2ln", "malformed payload"},
		"alg none":         {signToken(t, "ES256", key, map[string]any{"alg": "none"}, claims), `algorithm "none" not allowed`},
		"alg not allowed":  {signToken(t, "ES384", keyFor("ES384"), nil, claims), `algorithm "ES384" not allowed`},
		"typ not jwt":      {signToken(t, "ES256", key, map[string]any{"typ": "dpop+jwt"}, claims), "is not a JWT"},
		"crit":             {signToken(t, "ES256", key, map[string]any{"crit": []string{"exp"}}, claims), "crit"},
	}
	for name, tc := range cases {
		_, err := parseCompactJWS(tc.token, allowed)
		if !errors.Is(err, auth.ErrInvalidCredentials) || !strings.Contains(reasonOf(err), tc.reason) {
			t.Errorf("%s: err = %v, want reason %q", name, err, tc.reason)
		}
	}

	for _, typ := range []string{"JWT", "at+jwt", "application/at+jwt"} {
		token := signToken(t, "ES256", key, map[string]any{"typ": typ, "kid": "k1"}, claims)
		jws, err := parseCompactJWS(token, allowed)
		if err != nil || jws.header.KeyID != "k1" {
			t.Errorf("typ %s: %v", typ, err)
		}
	}
}

func TestLooksLikeJWS(t *testing.T) {
	token := signToken(t, "ES256", keyFor("ES256"), nil, map[string]any{"sub": "a"})
	if !LooksLikeJWS(token) {
		t.Error("a JWT is not recognized")
	}
	for _, value := range []string{strings.Repeat("ab", 32), "a.b.c", "e30.e30.c2ln", ""} {
		if LooksLikeJWS(value) {
			t.Errorf("%q taken for a JWT", value)
		}
	}
}

func TestClaimTimes(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	skew := time.Minute
	cases := map[string]struct {
		payload string
		reason  string
	}{
		"valid":            {`{"exp": 1800000100, "nbf": 1799999900, "iat": 1799999900}`, ""},
		"expired in skew":  {`{"exp": 1799999970}`, ""},
		"fractional exp":   {`{"exp": 1800000000.5}`, ""},
		"expired":          {`{"exp": 1799999900}`, "expired"},
		"no exp":           {`{"sub": "a"}`, "exp is missing"},
		"exp a string":     {`{"exp": "1800000100"}`, "exp is not a number"},
		"not valid yet":    {`{"exp": 1800001000, "nbf": 1800000100}`, "nbf"},
		"nbf in skew":      {`{"exp": 1800001000, "nbf": 1800000030}`, ""},
		"issued in future": {`{"exp": 1800001000, "iat": 1800000100}`, "iat"},
		"exp out of range": {`{"exp": 1e999}`, "exp is not a number"},
		"nbf a string":     {`{"exp": 1800001000, "nbf": "soon"}`, "nbf is not a number"},
		"iat a string":     {`{"exp": 1800001000, "iat": "now"}`, "iat is not a number"},
	}
	for name, tc := range cases {
		claims, err := decodeClaims([]byte(tc.payload))
		if err != nil {
			t.Fatal(err)
		}
		err = claims.checkTimes(now, skew)
		if reason := reasonOf(err); (tc.reason == "" && err != nil) || !strings.Contains(reason, tc.reason) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.reason)
		}
	}
}

// TestDecodeClaimsRefusals checks that a payload that is not a JSON object is refused, and
// that an invalid claim path finds nothing.
func TestDecodeClaimsRefusals(t *testing.T) {
	for _, payload := range []string{"", "null", "[1]", `{"sub":`} {
		if _, err := decodeClaims([]byte(payload)); reasonOf(err) != "malformed payload" {
			t.Errorf("%q: err = %v, want malformed payload", payload, err)
		}
	}
	claims, err := decodeClaims([]byte(`{"sub": "alice"}`))
	if err != nil {
		t.Fatal(err)
	}
	if found := claims.lookup("a..b"); found != nil {
		t.Errorf("invalid path found %v", found)
	}
}

func TestClaimAudience(t *testing.T) {
	allowed := []string{"local-registry", "https://registry.example.com"}
	for payload, wantOK := range map[string]bool{
		`{"aud": "local-registry"}`:                            true,
		`{"aud": ["account", "https://registry.example.com"]}`: true,
		`{"aud": "account"}`:                                   false,
		`{"aud": ["account"]}`:                                 false,
		`{"aud": 42}`:                                          false,
		`{}`:                                                   false,
	} {
		claims, _ := decodeClaims([]byte(payload))
		if err := claims.checkAudience(allowed); (err == nil) != wantOK {
			t.Errorf("%s: err = %v", payload, err)
		}
	}
}

func TestClaimPaths(t *testing.T) {
	claims, err := decodeClaims([]byte(`{
		"sub": "alice", "scope": "read  publish", "scp": ["read", 3, "", "publish"],
		"realm_access": {"roles": ["lr-publish", "offline"]},
		"resource_access": {"local-registry": {"roles": ["admin"]}},
		"urn:zitadel:iam:org:project:roles": {"publisher": {"123": "corp"}, "reader": {}},
		"https://example.com/claims": {"groups": ["ops"]},
		"ref_protected": true, "run_number": 42,
		"roles": [{"owner": "built-in", "name": "lr publishers"}, {"owner": "built-in", "name": "lr-admins"}, {"owner": "x"}, {"name": "lr-admins"}],
		"orgs": [{"teams": ["a", "b"]}, {"teams": "c"}, [{"teams": ["a"]}]],
		"emails": ["a@example.com", "b@example.com"]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	lists := map[string]string{
		"scope":              "read,publish",
		"scp":                "read,3,publish",
		"realm_access.roles": "lr-publish,offline",
		`resource_access["local-registry"].roles`: "admin",
		"resource_access.local-registry.roles":    "admin",
		"urn:zitadel:iam:org:project:roles":       "publisher,reader",
		`["https://example.com/claims"].groups`:   "ops",
		"missing.path":                            "",
		"sub.roles":                               "",
		"run_number":                              "42",
		// Casdoor: arrays of objects, the path names the field to read in each.
		"roles":      "",
		"roles.name": "lr publishers,lr-admins",
		"orgs.teams": "a,b,c",
	}
	for path, want := range lists {
		if got := strings.Join(claims.listAt(path), ","); got != want {
			t.Errorf("listAt(%s) = %q, want %q", path, got, want)
		}
	}
	for path, want := range map[string]struct {
		value string
		count int
	}{
		"sub": {"alice", 1}, "ref_protected": {"true", 1}, "run_number": {"42", 1}, "realm_access": {"", 0},
		"resource_access.local-registry.roles": {"admin", 1},
		"emails":                               {"", 2}, // ambiguous
		"roles.owner":                          {"", 3},
		"missing":                              {"", 0},
	} {
		if got, count := claims.stringAt(path); got != want.value || count != want.count {
			t.Errorf("stringAt(%s) = %q, %d, want %q, %d", path, got, count, want.value, want.count)
		}
	}

	required := map[string]map[string]string{
		"string equal":    {"sub": "alice"},
		"boolean":         {"ref_protected": "true"},
		"number":          {"run_number": "42"},
		"array holds":     {"realm_access.roles": "offline"},
		"in objects":      {"roles.name": "lr-admins"},
		"several, all ok": {"sub": "alice", "realm_access.roles": "lr-publish"},
	}
	for name, claimsWanted := range required {
		if err := claims.checkRequired(claimsWanted); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, claimsWanted := range map[string]map[string]string{
		"other value":   {"sub": "bob"},
		"not in array":  {"realm_access.roles": "admin"},
		"missing claim": {"repository_owner": "my-org"},
		"one of two":    {"sub": "alice", "ref_protected": "false"},
	} {
		if err := claims.checkRequired(claimsWanted); !strings.Contains(reasonOf(err), "required claim") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestParseClaimPath(t *testing.T) {
	for path, want := range map[string]string{
		"sub":                             "sub",
		"realm_access.roles":              "realm_access|roles",
		`resource_access["lr.app"].roles`: "resource_access|lr.app|roles",
		`["https://example.com/x"]`:       "https://example.com/x",
		`a["b"]["c"]`:                     "a|b|c",
	} {
		segments, err := auth.ParseClaimPath(path)
		if err != nil || strings.Join(segments, "|") != want {
			t.Errorf("%s: %q, %v", path, segments, err)
		}
	}
	for _, path := range []string{"", ".a", "a.", "a..b", `a["b"]c`, `a[b]`, `a["b`} {
		if _, err := auth.ParseClaimPath(path); err == nil {
			t.Errorf("%q: want an error", path)
		}
	}
}
