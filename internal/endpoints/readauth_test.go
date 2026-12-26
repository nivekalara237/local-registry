package endpoints_test

import (
	"encoding/base64"
	"net/http"
	"testing"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/endpoints"
	"github.com/nivekalara237/local-registry/internal/testutil"
)

// readServer serves the product, schema and upload routes with cfg, and records the audit log
// at the returned path.
func readServer(t *testing.T, cfg endpoints.UploadConfig) (string, http.Handler) {
	t.Helper()
	_, reg := testutil.NewRegistry(t)
	auditLog, auditPath := testutil.TempAudit(t)
	reg.Audit = auditLog
	endpoints.AddUploadRoutes(reg, cfg)
	endpoints.AddProductRoutes(reg)
	endpoints.AddProductSchemaRoutes(reg)
	return auditPath, reg.Handler()
}

func TestReadsAreAnonymousByDefault(t *testing.T) {
	_, h := readServer(t, endpoints.UploadConfig{Token: testutil.TestToken})
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/products"}); rec.Code != http.StatusOK {
		t.Fatalf("GET /products without credentials: status = %d", rec.Code)
	}
}

func TestProtectedReads(t *testing.T) {
	auditPath, h := readServer(t, endpoints.UploadConfig{
		Token:        testutil.TestToken,
		ProtectReads: true,
		Auth: &auth.AuthConfig{Type: auth.AuthMethodBasic, Basic: auth.BasicConfig{Users: []auth.BasicUser{
			{Username: "alice", Password: base64.StdEncoding.EncodeToString([]byte("alice-pw")), Scopes: auth.Scopes{"read", "publish"}},
			{Username: "reader", Password: base64.StdEncoding.EncodeToString([]byte("reader-pw"))},
			{Username: "writer", Password: base64.StdEncoding.EncodeToString([]byte("writer-pw")), Scopes: auth.Scopes{"publish"}},
		}}},
	})

	cases := []struct {
		name   string
		call   testutil.Call
		status int
	}{
		{"no credentials", testutil.Call{Method: "GET", Target: "/products"}, http.StatusUnauthorized},
		{"wrong password", testutil.Call{Method: "GET", Target: "/products", Header: basicHeader("alice", "wrong")}, http.StatusUnauthorized},
		{"legacy POST read", testutil.Call{Method: "POST", Target: "/releases/gitlab/latest"}, http.StatusUnauthorized},
		{"file download", testutil.Call{Method: "GET", Target: "/gitlab/artifacts/v0.1.0/files/a.bin"}, http.StatusUnauthorized},
		{"release search", testutil.Call{Method: "GET", Target: "/releases/search?publishedBy=basic:alice"}, http.StatusUnauthorized},
		{"release search, user", testutil.Call{Method: "GET", Target: "/releases/search?publishedBy=basic:alice", Header: basicHeader("reader", "reader-pw")}, http.StatusOK},
		{"user", testutil.Call{Method: "GET", Target: "/products", Header: basicHeader("alice", "alice-pw")}, http.StatusOK},
		{"upload token", testutil.Call{Method: "GET", Target: "/products", Token: testutil.TestToken}, http.StatusOK},
		{"public capabilities", testutil.Call{Method: "GET", Target: "/capabilities"}, http.StatusOK},
		{"public schema", testutil.Call{Method: "GET", Target: "/registry/json-schema"}, http.StatusOK},
		{"write still checked", testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v0.1.0/files/a.bin", Body: "x", Header: basicHeader("alice", "alice-pw")}, http.StatusCreated},
		// Permissions: read for the reads, publish for the writes, none for /whoami.
		{"reader reads", testutil.Call{Method: "GET", Target: "/products", Header: basicHeader("reader", "reader-pw")}, http.StatusOK},
		{"reader cannot write", testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v0.1.0/files/b.bin", Body: "x", Header: basicHeader("reader", "reader-pw")}, http.StatusForbidden},
		{"writer cannot read", testutil.Call{Method: "GET", Target: "/products", Header: basicHeader("writer", "writer-pw")}, http.StatusForbidden},
		{"writer cannot POST a read", testutil.Call{Method: "POST", Target: "/releases/gitlab/latest", Header: basicHeader("writer", "writer-pw")}, http.StatusForbidden},
		{"writer writes", testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v0.1.0/files/c.bin", Body: "x", Header: basicHeader("writer", "writer-pw")}, http.StatusCreated},
		{"writer opens an upload session", testutil.Call{Method: "POST", Target: "/gitlab/artifacts/v0.1.0/uploads", Body: `{"name":"d.bin","size":1}`, Header: basicHeader("writer", "writer-pw")}, http.StatusCreated},
		{"writer asks who it is", testutil.Call{Method: "GET", Target: "/whoami", Header: basicHeader("writer", "writer-pw")}, http.StatusOK},
	}
	for _, tc := range cases {
		rec, _ := testutil.Do(t, h, tc.call)
		if rec.Code != tc.status {
			t.Errorf("%s: status = %d, want %d, body %s", tc.name, rec.Code, tc.status, rec.Body)
		}
		if tc.status == http.StatusUnauthorized && len(rec.Header().Values("WWW-Authenticate")) != 2 {
			t.Errorf("%s: challenges = %q", tc.name, rec.Header().Values("WWW-Authenticate"))
		}
	}

	failures := 0
	for _, event := range testutil.ReadAudit(t, auditPath) {
		if event["event"] == "auth_failed" {
			failures++
		}
	}
	if failures != 5 {
		t.Errorf("auth_failed events = %d, want 5 (one per refused read)", failures)
	}
}

func TestProtectedReadsWithoutAuthentication(t *testing.T) {
	_, h := readServer(t, endpoints.UploadConfig{ProtectReads: true})
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/products"}); rec.Code != http.StatusForbidden {
		t.Fatalf("protected reads without authentication: status = %d, want 403", rec.Code)
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/capabilities"}); rec.Code != http.StatusOK {
		t.Fatalf("public path: status = %d", rec.Code)
	}
}
