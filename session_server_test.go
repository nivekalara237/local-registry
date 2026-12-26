package local_registry

import (
	"bytes"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/endpoints"
	"github.com/nivekalara237/local-registry/internal/testutil"
)

const uiOrigin = "http://localhost:5192"

// sessionCORSHandler is corsHandler with login sessions: credentials are allowed.
func sessionCORSHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /products", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("POST "+endpoints.SessionPath, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("DELETE "+endpoints.SessionPath, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("POST /auth/oidc/kc/login", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("POST /auth/oidc/kc/logout", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("PUT /p/artifacts/v1/files/a", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusCreated) })
	return corsMiddleware([]string{uiOrigin}, true, mux)
}

func TestCORSWithLoginSessions(t *testing.T) {
	h := sessionCORSHandler()

	rec := corsRequest(h, "OPTIONS", "/products", "Origin", uiOrigin, "Access-Control-Request-Method", "GET")
	if rec.Header().Get("Access-Control-Allow-Credentials") != "true" ||
		!strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "X-Requested-With") {
		t.Errorf("GET preflight: %v", rec.Header())
	}
	rec = corsRequest(h, "GET", "/products", "Origin", uiOrigin)
	if rec.Header().Get("Access-Control-Allow-Origin") != uiOrigin || rec.Header().Get("Access-Control-Allow-Credentials") != "true" ||
		!strings.Contains(rec.Header().Get("Access-Control-Expose-Headers"), "Retry-After") {
		t.Errorf("GET: %v", rec.Header())
	}
	for _, method := range []string{"POST", "DELETE"} {
		rec = corsRequest(h, "OPTIONS", endpoints.SessionPath, "Origin", uiOrigin, "Access-Control-Request-Method", method)
		if rec.Header().Get("Access-Control-Allow-Methods") != "POST, DELETE" || rec.Header().Get("Access-Control-Allow-Credentials") != "true" {
			t.Errorf("%s preflight of the login route: %v", method, rec.Header())
		}
		rec = corsRequest(h, method, endpoints.SessionPath, "Origin", uiOrigin)
		if rec.Header().Get("Access-Control-Allow-Origin") != uiOrigin || rec.Header().Get("Access-Control-Allow-Credentials") != "true" {
			t.Errorf("%s of the login route: %v", method, rec.Header())
		}
	}

	// A write from the allowed origins, with the session cookie and its anti-CSRF token only:
	// no Authorization (webapp_server_test: without sessions, no write at all).
	for _, method := range []string{"PUT", "POST", "DELETE"} {
		rec = corsRequest(h, "OPTIONS", "/p/artifacts/v1/files/a", "Origin", uiOrigin, "Access-Control-Request-Method", method)
		allowHeaders := rec.Header().Get("Access-Control-Allow-Headers")
		if rec.Header().Get("Access-Control-Allow-Origin") != uiOrigin || rec.Header().Get("Access-Control-Allow-Credentials") != "true" ||
			!strings.Contains(allowHeaders, endpoints.CSRFHeader) || strings.Contains(allowHeaders, "Authorization") {
			t.Errorf("%s preflight: %v", method, rec.Header())
		}
	}
	rec = corsRequest(h, "PUT", "/p/artifacts/v1/files/a", "Origin", uiOrigin, "Cookie", endpoints.SessionCookieName+"=s")
	if rec.Code != http.StatusCreated || rec.Header().Get("Access-Control-Allow-Origin") != uiOrigin || rec.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Errorf("PUT with the cookie: status %d, %v", rec.Code, rec.Header())
	}
	// PATCH and the other methods stay out of reach.
	rec = corsRequest(h, "OPTIONS", "/products", "Origin", uiOrigin, "Access-Control-Request-Method", "PATCH")
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("PATCH preflight allowed: %v", rec.Header())
	}
}

func TestCookieWriteFromAnotherOriginRefused(t *testing.T) {
	h := sessionCORSHandler()
	const write = "/p/artifacts/v1/files/a"
	if rec := corsRequest(h, "PUT", write, "Origin", "https://evil.example", "Cookie", endpoints.SessionCookieName+"=s"); rec.Code != http.StatusForbidden {
		t.Errorf("write with the cookie from a foreign origin: status %d, want 403", rec.Code)
	}
	// The server's own origin, a write with Authorization, and a write without Origin pass to
	// the route, which checks the credentials.
	if rec := corsRequest(h, "PUT", "http://localhost:8077"+write, "Origin", "http://localhost:8077", "Cookie", endpoints.SessionCookieName+"=s"); rec.Code != http.StatusCreated {
		t.Errorf("own origin: status %d", rec.Code)
	}
	if rec := corsRequest(h, "PUT", write, "Origin", "https://evil.example", "Authorization", "Bearer x"); rec.Code != http.StatusCreated || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("write with Authorization from a foreign origin: status %d, %v", rec.Code, rec.Header())
	}
	if rec := corsRequest(h, "PUT", write, "Cookie", endpoints.SessionCookieName+"=s"); rec.Code != http.StatusCreated {
		t.Errorf("without Origin: status %d", rec.Code)
	}
}

func TestLoginFromAnotherOriginRefused(t *testing.T) {
	h := sessionCORSHandler()
	for _, method := range []string{"POST", "DELETE"} {
		if rec := corsRequest(h, method, endpoints.SessionPath, "Origin", "https://evil.example"); rec.Code != http.StatusForbidden {
			t.Errorf("%s from a foreign origin: status %d, want 403", method, rec.Code)
		}
	}
	// The server's own origin (the web interface it serves) and clients without Origin (curl) pass.
	if rec := corsRequest(h, "POST", "http://localhost:8077"+endpoints.SessionPath, "Origin", "http://localhost:8077"); rec.Code != http.StatusOK {
		t.Errorf("own origin: status %d", rec.Code)
	}
	if rec := corsRequest(h, "POST", endpoints.SessionPath); rec.Code != http.StatusOK {
		t.Errorf("without Origin: status %d", rec.Code)
	}
	// Reads from a foreign origin pass unchanged, without CORS headers, as before.
	if rec := corsRequest(h, "GET", "/products", "Origin", "https://evil.example"); rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("foreign read: %d %v", rec.Code, rec.Header())
	}
}

func TestCORSWithoutLoginSessionsUnchanged(t *testing.T) {
	h := corsHandler()
	rec := corsRequest(h, "OPTIONS", "/products", "Origin", "https://ui.corp.example", "Access-Control-Request-Method", "GET")
	if rec.Header().Get("Access-Control-Allow-Headers") != "Authorization, Range, If-None-Match, If-Modified-Since" ||
		rec.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Errorf("preflight: %v", rec.Header())
	}
	rec = corsRequest(h, "GET", "/products", "Origin", "https://ui.corp.example")
	if rec.Header().Get("Access-Control-Expose-Headers") != "Link, Content-Range, Content-Length, Accept-Ranges, ETag, Last-Modified, WWW-Authenticate" {
		t.Errorf("GET: %v", rec.Header())
	}
	if rec := corsRequest(corsMiddleware(nil, false, http.NotFoundHandler()), "POST", endpoints.SessionPath, "Origin", "https://evil.example"); rec.Code != http.StatusNotFound {
		t.Errorf("without sessions, the login route is not handled: status %d", rec.Code)
	}
}

// TestRequestLogHoldsNoSecret logs in and reads with the cookie through the request log, and
// checks that neither the password, the token, the session id nor its headers are printed.
func TestRequestLogHoldsNoSecret(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	_, reg := testutil.NewRegistry(t)
	endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{
		Token:        testutil.TestToken,
		ProtectReads: true,
		Auth: &auth.AuthConfig{
			Type: auth.AuthMethodBasic,
			Basic: auth.BasicConfig{Users: []auth.BasicUser{
				{Username: "alice", Password: base64.StdEncoding.EncodeToString([]byte("alice-pw"))},
			}},
			Session: auth.SessionConfig{Enable: true},
		},
	})
	endpoints.AddProductRoutes(reg)
	h := logMiddleware(corsMiddleware([]string{uiOrigin}, true, reg.Handler()))

	send := func(method, target string, header ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		req.Header.Set("Origin", uiOrigin)
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:alice-pw"))
	login := send("POST", "http://localhost"+endpoints.SessionPath, "Authorization", basic)
	if login.Code != http.StatusOK {
		t.Fatalf("login: %d %s", login.Code, login.Body)
	}
	cookie := login.Result().Cookies()[0]
	send("GET", "/products", "Cookie", cookie.Name+"="+cookie.Value)
	send("GET", "/products", "Authorization", "Bearer "+testutil.TestToken)
	send("POST", "http://localhost"+endpoints.SessionPath, "Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("alice:wrong-pw")))
	send("DELETE", "http://localhost"+endpoints.SessionPath, "Cookie", cookie.Name+"="+cookie.Value)

	logged := buf.String()
	if !strings.Contains(logged, "path=/products") {
		t.Fatalf("the requests were not logged: %s", logged)
	}
	for _, secret := range []string{cookie.Value, "alice-pw", "wrong-pw", testutil.TestToken, basic[len("Basic "):], "Cookie", "Set-Cookie", "Authorization"} {
		if strings.Contains(logged, secret) {
			t.Errorf("the request log holds %q:\n%s", secret, logged)
		}
	}
}

func TestOIDCSelfLoginCORS(t *testing.T) {
	h := sessionCORSHandler()
	const selfLogin = "/auth/oidc/kc/login"

	rec := corsRequest(h, "OPTIONS", selfLogin, "Origin", uiOrigin, "Access-Control-Request-Method", "POST")
	if rec.Header().Get("Access-Control-Allow-Methods") != "POST" || rec.Header().Get("Access-Control-Allow-Credentials") != "true" ||
		!strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Content-Type") {
		t.Errorf("preflight of the self-login: %v", rec.Header())
	}
	rec = corsRequest(h, "POST", selfLogin, "Origin", uiOrigin)
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != uiOrigin {
		t.Errorf("self-login from the web interface: status %d, %v", rec.Code, rec.Header())
	}
	// Login CSRF: a page of another site cannot log the browser in.
	if rec := corsRequest(h, "POST", selfLogin, "Origin", "https://evil.example"); rec.Code != http.StatusForbidden {
		t.Errorf("self-login from a foreign origin: status %d, want 403", rec.Code)
	}
	if rec := corsRequest(h, "POST", selfLogin); rec.Code != http.StatusOK {
		t.Errorf("self-login without Origin (curl): status %d", rec.Code)
	}
}

// TestOIDCLogoutCORS checks that only the allowed origins may post the logout at an issuer: a
// page of another site cannot send the browser to the issuer's logout.
func TestOIDCLogoutCORS(t *testing.T) {
	h := sessionCORSHandler()
	const logout = "/auth/oidc/kc/logout"
	if rec := corsRequest(h, "POST", logout, "Origin", uiOrigin); rec.Code != http.StatusOK {
		t.Errorf("logout from the web interface: status %d", rec.Code)
	}
	if rec := corsRequest(h, "POST", logout, "Origin", "https://evil.example"); rec.Code != http.StatusForbidden {
		t.Errorf("logout from a foreign origin: status %d, want 403", rec.Code)
	}
	rec := corsRequest(h, "OPTIONS", logout, "Origin", uiOrigin, "Access-Control-Request-Method", "POST")
	if rec.Header().Get("Access-Control-Allow-Methods") != "POST" {
		t.Errorf("preflight of the logout: %v", rec.Header())
	}
}
