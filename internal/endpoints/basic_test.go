package endpoints_test

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/core"
	"github.com/nivekalara237/local-registry/internal/endpoints"
	"github.com/nivekalara237/local-registry/internal/testutil"
)

// basicHeader is the Authorization header of a Basic user.
func basicHeader(username, password string) map[string]string {
	return map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(username+":"+password))}
}

// basicServer serves the upload routes with the users alice (password "alice-pw", read and
// publish) and bob (password "bob-pw", no scopes: read only), and the test upload token, and records the audit log at the returned path.
func basicServer(t *testing.T) (root, auditPath string, h http.Handler) {
	t.Helper()
	root, reg := testutil.NewRegistry(t)
	auditLog, auditPath := testutil.TempAudit(t)
	reg.Audit = auditLog
	endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{
		Token: testutil.TestToken,
		Auth: &auth.AuthConfig{Type: auth.AuthMethodBasic, Basic: auth.BasicConfig{Users: []auth.BasicUser{
			{Username: "alice", Password: base64.StdEncoding.EncodeToString([]byte("alice-pw")), Scopes: auth.Scopes{"read", "publish"}},
			{Username: "bob", Password: base64.StdEncoding.EncodeToString([]byte("bob-pw"))}, // no scopes: read only
		}}},
	})
	return root, auditPath, reg.Mux
}

// putAllWith uploads files to gitlab/<version> with header, artifacts.json last.
func putAllWith(t *testing.T, h http.Handler, version string, files map[string]string, header map[string]string) {
	t.Helper()
	names := slices.Sorted(maps.Keys(files))
	if i := slices.Index(names, "artifacts.json"); i >= 0 {
		names = append(slices.Delete(names, i, i+1), "artifacts.json")
	}
	for _, name := range names {
		rec, _ := testutil.Do(t, h, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/" + version + "/files/" + name, Body: files[name], Header: header})
		if rec.Code != http.StatusCreated {
			t.Fatalf("PUT %s: status = %d, body = %s", name, rec.Code, rec.Body)
		}
	}
}

func publishedByOf(t *testing.T, root, version string) string {
	t.Helper()
	final, _ := core.NewLayout(root).VersionDir("gitlab", version)
	raw, err := os.ReadFile(filepath.Join(final, "release.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc endpoints.ReleaseDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.PublishedBy
}

func TestBasicUserPublishes(t *testing.T) {
	root, auditPath, h := basicServer(t)
	alice := basicHeader("alice", "alice-pw")

	putAllWith(t, h, "v0.1.0", standardRelease(t, "0.1.0"), alice)
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: "/gitlab/artifacts/v0.1.0/publish", Header: alice}); rec.Code != http.StatusOK {
		t.Fatalf("publish: status = %d, body = %s", rec.Code, rec.Body)
	}
	if got := publishedByOf(t, root, "v0.1.0"); got != "basic:alice" {
		t.Errorf("publishedBy = %q, want basic:alice", got)
	}

	// The upload token still works next to the users, and is recorded by its token_id.
	testutil.PutAll(t, h, "v0.2.0", standardRelease(t, "0.2.0"))
	testutil.PublishOK(t, h, "/gitlab/artifacts/v0.2.0/publish")
	if got := publishedByOf(t, root, "v0.2.0"); got != "1ec1c26b50d5" {
		t.Errorf("publishedBy with the token = %q, want its token_id", got)
	}

	checked := 0
	for _, event := range testutil.ReadAudit(t, auditPath) {
		if event["event"] != "upload" && event["event"] != "publish" {
			continue
		}
		checked++
		switch event["version"] {
		case "v0.1.0":
			if event["principal"] != "basic:alice" || event["token_id"] != nil {
				t.Errorf("alice's event = %v", event)
			}
		case "v0.2.0":
			if event["token_id"] != "1ec1c26b50d5" || event["principal"] != nil {
				t.Errorf("token event = %v", event)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no upload or publish event in the audit log")
	}

	// bob has no scopes: he may read, not publish.
	bob := basicHeader("bob", "bob-pw")
	for _, call := range []testutil.Call{
		{Method: "PUT", Target: "/gitlab/artifacts/v0.3.0/files/a.bin", Body: "x", Header: bob},
		{Method: "POST", Target: "/gitlab/artifacts/v0.1.0/publish", Header: bob},
	} {
		if rec, _ := testutil.Do(t, h, call); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s by bob: status %d, body %s", call.Method, call.Target, rec.Code, rec.Body)
		}
	}
	events := testutil.ReadAudit(t, auditPath)
	if last := events[len(events)-1]; last["event"] != "permission_denied" || last["principal"] != "basic:bob" {
		t.Errorf("audit = %v", last)
	}
}

func TestBasicRefusals(t *testing.T) {
	_, auditPath, h := basicServer(t)
	put := "/gitlab/artifacts/v0.1.0/files/a.bin"
	for name, header := range map[string]map[string]string{
		"wrong password": basicHeader("alice", "wrong"),
		"unknown user":   basicHeader("mallory", "alice-pw"),
		"no credentials": nil,
		"wrong token":    {"Authorization": "Bearer wrong"},
	} {
		rec, res := testutil.Do(t, h, testutil.Call{Method: "PUT", Target: put, Body: "x", Header: header})
		if rec.Code != http.StatusUnauthorized || !strings.Contains(res["error"].(string), "send Basic or Bearer") {
			t.Errorf("%s: status %d, body %s", name, rec.Code, rec.Body)
		}
		challenges := rec.Header().Values("WWW-Authenticate")
		if len(challenges) != 2 || !strings.HasPrefix(challenges[0], "Basic ") || challenges[1] != "Bearer" {
			t.Errorf("%s: challenges = %q", name, challenges)
		}
	}
	for _, event := range testutil.ReadAudit(t, auditPath) {
		if event["event"] != "auth_failed" {
			t.Errorf("unexpected event %v", event)
		}
		if strings.Contains(event["error"].(string), "alice-pw") {
			t.Errorf("the audit log reveals a password: %v", event)
		}
	}
}
