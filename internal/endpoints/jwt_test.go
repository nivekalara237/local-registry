package endpoints_test

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/endpoints"
	"github.com/nivekalara237/local-registry/internal/testutil"
	"github.com/nivekalara237/local-registry/internal/testutil/jwttest"
)

// jwtTestServer is a registry served by jwtServer.
type jwtTestServer struct {
	root, auditPath string
	h               http.Handler
	// background is the number of tasks the registry runs with the server.
	background int
}

// jwtServer serves the upload routes with auth.type oauth2 (one issuer, corp, whose key is the
// file of issuer: read for every token, publish for the group lr-publish), the test upload
// token and login sessions.
func jwtServer(t *testing.T, issuer *jwttest.JWTIssuer) jwtTestServer {
	t.Helper()
	root, reg := testutil.NewRegistry(t)
	auditLog, auditPath := testutil.TempAudit(t)
	reg.Audit = auditLog
	endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{
		Token: testutil.TestToken,
		Auth: &auth.AuthConfig{
			Type: auth.AuthMethodOAuth2,
			OAuth2: &auth.OAuth2Config{Issuers: []auth.Issuer{{
				Name: "corp", Issuer: "https://sso.example.com", Audience: []string{"local-registry"},
				PublicKeyFile: issuer.KeyFile,
				Claims:        auth.Claims{Name: "preferred_username", Email: "email", Roles: "groups"},
				Permissions: &auth.OAuth2Permissions{
					Read:    &auth.OAuth2Permission{AnyToken: true},
					Publish: &auth.OAuth2Permission{Roles: []string{"lr-publish"}},
				},
			}}},
			Session: auth.SessionConfig{Enable: true},
		},
	})
	return jwtTestServer{root: root, auditPath: auditPath, h: reg.Handler(), background: len(reg.Background)}
}

// aliceClaims are the claims of a token of alice, valid for lifetime.
func aliceClaims(lifetime time.Duration) map[string]any {
	return map[string]any{
		"iss": "https://sso.example.com", "aud": "local-registry", "sub": "u-42",
		"preferred_username": "alice", "email": "alice@example.com", "groups": []string{"lr-publish"},
		"exp": time.Now().Add(lifetime).Unix(),
	}
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func TestJWTWhoAmIAndPublish(t *testing.T) {
	issuer := jwttest.NewJWTIssuer(t)
	server := jwtServer(t, issuer)
	root, auditPath, h := server.root, server.auditPath, server.h
	token := issuer.Sign(t, aliceClaims(5*time.Minute))

	rec, res := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/whoami", Header: bearer(token)})
	if rec.Code != http.StatusOK || res["method"] != "oauth2" || res["subject"] != "oauth2:corp:u-42" || res["name"] != "alice" ||
		res["email"] != "alice@example.com" || res["roles"] == nil {
		t.Fatalf("whoami: status %d, body %s", rec.Code, rec.Body)
	}

	// The upload token still works beside the JWTs.
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/whoami", Header: bearer(testutil.TestToken)}); rec.Code != http.StatusOK {
		t.Errorf("upload token: status %d", rec.Code)
	}

	putAllWith(t, h, "v1.0.0", standardRelease(t, "1.0.0"), bearer(token))
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: "/gitlab/artifacts/v1.0.0/publish", Header: bearer(token)}); rec.Code != http.StatusOK {
		t.Fatalf("publish: status %d, body %s", rec.Code, rec.Body)
	}
	if by := publishedByOf(t, root, "v1.0.0"); by != "oauth2:corp:u-42" {
		t.Errorf("publishedBy = %q", by)
	}
	var published map[string]any
	for _, event := range testutil.ReadAudit(t, auditPath) {
		if event["event"] == "publish" {
			published = event
		}
	}
	if published["principal"] != "oauth2:corp:u-42" || published["email"] != "alice@example.com" {
		t.Errorf("publish event = %v", published)
	}

	// The purge of the login sessions and the refresh of the issuer keys (which returns at once
	// for a key file) run with the server.
	if server.background != 2 {
		t.Errorf("background tasks = %d, want 2", server.background)
	}
}

func TestJWTPermissions(t *testing.T) {
	issuer := jwttest.NewJWTIssuer(t)
	server := jwtServer(t, issuer)
	claims := aliceClaims(5 * time.Minute)
	claims["sub"], claims["preferred_username"], claims["groups"] = "u-7", "bob", []string{"staff"}
	bob := bearer(issuer.Sign(t, claims))

	rec, res := testutil.Do(t, server.h, testutil.Call{Method: "GET", Target: "/whoami", Header: bob})
	if scopes, _ := res["scopes"].([]any); rec.Code != http.StatusOK || len(scopes) != 1 || scopes[0] != "read" {
		t.Fatalf("whoami of bob: status %d, body %s", rec.Code, rec.Body)
	}
	rec, _ = testutil.Do(t, server.h, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v1.0.0/files/app.bin", Body: "x", Header: bob})
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "permission publish required") {
		t.Fatalf("upload by bob: status %d, body %s", rec.Code, rec.Body)
	}
	events := testutil.ReadAudit(t, server.auditPath)
	if last := events[len(events)-1]; last["event"] != "permission_denied" || last["permission"] != "publish" ||
		last["principal"] != "oauth2:corp:u-7" {
		t.Errorf("audit = %v, want permission_denied for publish", last)
	}
}

func TestJWTRefusalReasonInAudit(t *testing.T) {
	issuer := jwttest.NewJWTIssuer(t)
	server := jwtServer(t, issuer)
	auditPath, h := server.auditPath, server.h
	expired := issuer.Sign(t, aliceClaims(-time.Hour))

	rec, res := testutil.Do(t, h, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v1.0.0/files/app.bin", Body: "x", Header: bearer(expired)})
	if rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "expired") {
		t.Fatalf("expired token: status %d, body %v: the client gets the generic message", rec.Code, res)
	}
	events := testutil.ReadAudit(t, auditPath)
	last := events[len(events)-1]
	if last["event"] != "auth_failed" || last["reason"] != "expired" {
		t.Errorf("audit = %v, want auth_failed with reason expired", last)
	}
	raw, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), expired) || strings.Contains(string(raw), strings.Split(expired, ".")[2]) {
		t.Error("the audit log holds the token")
	}

	// Refused at login too.
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: loginURL, Header: bearer(expired)}); rec.Code != http.StatusUnauthorized {
		t.Errorf("login with an expired token: status %d", rec.Code)
	}
	events = testutil.ReadAudit(t, auditPath)
	if last := events[len(events)-1]; last["event"] != "session_login_failed" || last["reason"] != "expired" {
		t.Errorf("login audit = %v", last)
	}
}

func TestJWTSessionEndsWithTheToken(t *testing.T) {
	issuer := jwttest.NewJWTIssuer(t)
	h := jwtServer(t, issuer).h
	rec, res := testutil.Do(t, h, testutil.Call{Method: "POST", Target: loginURL, Header: bearer(issuer.Sign(t, aliceClaims(10*time.Minute)))})
	if rec.Code != http.StatusOK || res["subject"] != "oauth2:corp:u-42" {
		t.Fatalf("login: status %d, body %s", rec.Code, rec.Body)
	}
	var maxAge int
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == endpoints.SessionCookieName {
			maxAge = cookie.MaxAge
		}
	}
	// The token ends in 10 minutes, before the 24 hours of absolute-timeout.
	if maxAge <= 590 || maxAge > 600 {
		t.Errorf("Max-Age = %s, want about 600", strconv.Itoa(maxAge))
	}
}
