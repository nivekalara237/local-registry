package endpoints_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nivekalara237/local-registry/internal/endpoints"
	"github.com/nivekalara237/local-registry/internal/testutil"
)

func whoAmI(t *testing.T, h http.Handler, call testutil.Call) (int, endpoints.WhoAmI) {
	t.Helper()
	call.Method, call.Target = "GET", "/whoami"
	rec, _ := testutil.Do(t, h, call)
	var answer endpoints.WhoAmI
	_ = json.Unmarshal(rec.Body.Bytes(), &answer)
	return rec.Code, answer
}

func TestWhoAmI(t *testing.T) {
	_, _, h := basicServer(t) // anonymous reads: /whoami needs credentials anyway

	code, answer := whoAmI(t, h, testutil.Call{Header: basicHeader("alice", "alice-pw")})
	if code != http.StatusOK || answer.Method != "basic" || answer.Name != "alice" || answer.Subject != "basic:alice" || answer.TokenID != "" {
		t.Errorf("alice: %d %+v", code, answer)
	}
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/whoami", Header: basicHeader("alice", "alice-pw")})
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "HEAD", Target: "/whoami", Header: basicHeader("alice", "alice-pw")}); rec.Code != http.StatusOK {
		t.Errorf("HEAD: status %d", rec.Code)
	}
	code, answer = whoAmI(t, h, testutil.Call{Token: testutil.TestToken})
	if code != http.StatusOK || answer.Method != "token" || answer.TokenID != "1ec1c26b50d5" || answer.Subject != "token:1ec1c26b50d5" {
		t.Errorf("token: %d %+v", code, answer)
	}
	for name, call := range map[string]testutil.Call{
		"no credentials": {},
		"wrong password": {Header: basicHeader("alice", "wrong")},
		"wrong token":    {Token: "wrong"},
	} {
		if code, _ := whoAmI(t, h, call); code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, code)
		}
	}

	_, disabled := testutil.NewUploadServer(t, endpoints.UploadConfig{})
	if code, _ := whoAmI(t, disabled, testutil.Call{Token: "anything"}); code != http.StatusForbidden {
		t.Errorf("no authentication configured: status %d, want 403", code)
	}
}

func TestWhoAmIIsAReservedProduct(t *testing.T) {
	_, h := testutil.NewUploadServer(t, endpoints.UploadConfig{Token: testutil.TestToken})
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "PUT", Target: "/whoami/artifacts/v1.0.0/files/a.bin", Body: "x", Token: testutil.TestToken})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("product whoami: status = %d, want 400", rec.Code)
	}
}
