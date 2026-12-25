package oauth2

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// rfcVectors are the signed examples of RFC 7515 (appendices A.2 to A.4) and RFC 8037
// (appendix A.4), with the public JWK of their signer: tokens this code did not sign, so a
// verification that only agrees with its own signer would fail them.
var rfcVectors = []struct {
	name, algorithm string
	jwk             map[string]any
	token           string
	// claims is true when the payload is a JSON object, as a JWT has: the whole parsing then runs.
	claims bool
}{
	{
		name: "RFC 7515 A.2", algorithm: "RS256", claims: true,
		jwk: map[string]any{"kty": "RSA", "e": "AQAB",
			"n": "ofgWCuLjybRlzo0tZWJjNiuSfb4p4fAkd_wWJcyQoTbji9k0l8W26mPddxHmfHQp" +
				"-Vaw-4qPCJrcS2mJPMEzP1Pt0Bm4d4QlL-yRT-SFd2lZS-pCgNMsD1W_YpRPEwOW" +
				"vG6b32690r2jZ47soMZo9wGzjb_7OMg0LOL-bSf63kpaSHSXndS5z5rexMdbBYUs" +
				"LA9e-KXBdQOS-UTo7WTBEMa2R2CapHg665xsmtdVMTBQY4uDZlxvb3qCo5ZwKh9k" +
				"G4LT6_I5IhlJH7aGhyxXFvUK-DWNmoudF8NAco9_h9iaGNj8q2ethFkMLs91kzk2" +
				"PAcDTW9gb54h4FRWyuXpoQ"},
		token: "eyJhbGciOiJSUzI1NiJ9.eyJpc3MiOiJqb2UiLA0KICJleHAiOjEzMDA4MTkzODA" +
			"sDQogImh0dHA6Ly9leGFtcGxlLmNvbS9pc19yb290Ijp0cnVlfQ.cC4hiUPoj9Ee" +
			"tdgtv3hF80EGrhuB__dzERat0XF9g2VtQgr9PJbu3XOiZj5RZmh7AAuHIm4Bh-0Q" +
			"c_lF5YKt_O8W2Fp5jujGbds9uJdbF9CUAr7t1dnZcAcQjbKBYNX4BAynRFdiuB--" +
			"f_nZLgrnbyTyWzO75vRK5h6xBArLIARNPvkSjtQBMHlb1L07Qe7K0GarZRmB_eSN" +
			"9383LcOLn6_dO--xi12jzDwusC-eOkHWEsqtFZESc6BfI7noOPqvhJ1phCnvWh6I" +
			"eYI2w9QOYEUipUTI8np6LbgGY9Fs98rqVt5AXLIhWkWywlVmtVrBp0igcN_IoypG" +
			"lUPQGe77Rw",
	},
	{
		name: "RFC 7515 A.3", algorithm: "ES256", claims: true,
		jwk: map[string]any{"kty": "EC", "crv": "P-256", "x": "f83OJ3D2xF1Bg8vub9tLe1gHMzV76e8Tus9uPHvRVEU", "y": "x_FEzRu9m36HLN_tue659LNpXW6pCyStikYjKIWI5a0"},
		token: "eyJhbGciOiJFUzI1NiJ9.eyJpc3MiOiJqb2UiLA0KICJleHAiOjEzMDA4MTkzODA" +
			"sDQogImh0dHA6Ly9leGFtcGxlLmNvbS9pc19yb290Ijp0cnVlfQ.DtEhU3ljbEg8" +
			"L38VWAfUAqOyKAM6-Xx-F4GawxaepmXFCgfTjDxw5djxLa8ISlSApmWQxfKTUJqP" +
			"P3-Kg6NU1Q",
	},
	{
		name: "RFC 7515 A.4", algorithm: "ES512",
		jwk: map[string]any{"kty": "EC", "crv": "P-521",
			"x": "AekpBQ8ST8a8VcfVOTNl353vSrDCLLJXmPk06wTjxrrjcBpXp5EOnYG_NjFZ6OvL" +
				"FV1jSfS9tsz4qUxcWceqwQGk",
			"y": "ADSmRA43Z1DSNx_RvcLI87cdL07l6jQyyBXMoxVg_l2Th-x3S1WDhjDly79ajL4K" +
				"kd0AZMaZmh9ubmf63e3kyMj2"},
		token: "eyJhbGciOiJFUzUxMiJ9.UGF5bG9hZA.AdwMgeerwtHoh-l192l60hp9wAHZFVJb" +
			"LfD_UxMi70cwnZOYaRI1bKPWROc-mZZqwqT2SI-KGDKB34XO0aw_7XdtAG8GaSwF" +
			"KdCAPZgoXD2YBJZCPEX3xKpRwcdOO8KpEHwJjyqOgzDO7iKvU8vcnwNrmxYbSW9E" +
			"RBXukOXolLzeO_Jn",
	},
	{
		name: "RFC 8037 A.4", algorithm: "EdDSA",
		jwk: map[string]any{"kty": "OKP", "crv": "Ed25519", "x": "11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo"},
		token: "eyJhbGciOiJFZERTQSJ9.RXhhbXBsZSBvZiBFZDI1NTE5IHNpZ25pbmc.hgyY0il" +
			"_MGCjP0JzlnLWG1PPOt7-09PGcvMg3AIbQR6dWbhijcNR4ki4iylGjg5BhVsPt9g" +
			"7sVvpAr_MuM0KAg",
	},
}

func TestRFCVectors(t *testing.T) {
	for _, vector := range rfcVectors {
		data, err := json.Marshal(map[string]any{"keys": []any{vector.jwk}})
		if err != nil {
			t.Fatal(err)
		}
		keys, err := parseJWKS(data)
		if err != nil || len(keys) != 1 || !keys[0].fits(vector.algorithm) {
			t.Fatalf("%s: JWK: %v", vector.name, err)
		}
		key := keys[0].key

		segments := strings.Split(vector.token, ".")
		signingInput := []byte(segments[0] + "." + segments[1])
		var signature []byte
		if vector.claims {
			jws, err := parseCompactJWS(vector.token, []string{vector.algorithm})
			if err != nil {
				t.Fatalf("%s: parse: %v", vector.name, err)
			}
			signingInput, signature = jws.signingInput, jws.signature
		} else {
			// Its payload is plain text, not claims: only the signature is checked.
			signature = mustDecode(t, segments[2])
		}
		if err := verifySignature(vector.algorithm, key, signingInput, signature); err != nil {
			t.Errorf("%s: the signature of the RFC is refused: %v", vector.name, err)
		}

		// The same signature over another payload must fail.
		tampered := append([]byte(nil), signingInput...)
		tampered[len(tampered)-1] ^= 1
		if err := verifySignature(vector.algorithm, key, tampered, signature); err == nil {
			t.Errorf("%s: a changed signing input is accepted", vector.name)
		}
	}
}

func mustDecode(t *testing.T, segment string) []byte {
	t.Helper()
	data, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
