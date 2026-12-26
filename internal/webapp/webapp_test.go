package webapp_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nivekalara237/local-registry/internal/webapp"
)

// app is a built interface: index.html, hashed assets, an unhashed file, a hidden file.
func app() fstest.MapFS {
	return fstest.MapFS{
		"index.html":             {Data: []byte("<!doctype html><title>localreui</title>")},
		"assets/index-3f1c.js":   {Data: []byte("console.log(1)")},
		"assets/index-9ab0.css":  {Data: []byte("body{}")},
		"theme.js":               {Data: []byte("theme()")},
		".gitkeep":               {Data: nil},
		"assets/.hidden/x.js":    {Data: []byte("secret")},
		"LICENSE":                {Data: []byte("Apache-2.0")},
		"nested/page/robots.txt": {Data: []byte("User-agent: *")},
	}
}

func handler(t *testing.T) http.Handler {
	t.Helper()
	h, err := webapp.Handler(app(), webapp.Config{APIURL: "https://registry.corp.example"})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func get(h http.Handler, method, target string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestComplete(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files fstest.MapFS
		want  bool
	}{
		{"index.html and assets/", app(), true},
		{"empty build/", fstest.MapFS{".gitkeep": {}}, false},
		{"no assets/", fstest.MapFS{"index.html": {Data: []byte("x")}}, false},
		{"no index.html", fstest.MapFS{"assets/a.js": {Data: []byte("x")}}, false},
		{"assets is a file", fstest.MapFS{"index.html": {Data: []byte("x")}, "assets": {Data: []byte("x")}}, false},
		{"index.html is a directory", fstest.MapFS{"index.html/x": {}, "assets/a.js": {}}, false},
	} {
		if got := webapp.Complete(tc.files); got != tc.want {
			t.Errorf("%s: Complete = %v, want %v", tc.name, got, tc.want)
		}
	}
	if _, err := webapp.Handler(fstest.MapFS{".gitkeep": {}}, webapp.Config{}); err == nil {
		t.Error("Handler accepted a build without index.html")
	}
}

func TestRoutes(t *testing.T) {
	h := handler(t)
	for _, tc := range []struct {
		target, wantBody, wantCache string
		wantStatus                  int
	}{
		{"/", "<!doctype html>", "no-cache", http.StatusOK},
		{"/products/orion-cli/versions/v2.0.0", "<!doctype html>", "no-cache", http.StatusOK}, // routed by the app
		{"/index.html", "<!doctype html>", "no-cache", http.StatusOK},
		{"/assets/index-3f1c.js", "console.log(1)", "public, max-age=31536000, immutable", http.StatusOK},
		{"/theme.js", "theme()", "no-cache", http.StatusOK},
		{"/nested/page/robots.txt", "User-agent: *", "no-cache", http.StatusOK},
		{"/assets/index-old.js", "404", "", http.StatusNotFound}, // never index.html in place of a script
		{"/.gitkeep", "404", "", http.StatusNotFound},
		{"/assets/.hidden/x.js", "404", "", http.StatusNotFound},
		{"/x/../assets/index-9ab0.css", "body{}", "public, max-age=31536000, immutable", http.StatusOK},
		{"/healthz", `{"status":"ok"}`, "no-store", http.StatusOK},
		{"/config.json", `{"apiUrl":"https://registry.corp.example"}`, "no-cache", http.StatusOK},
	} {
		rec := get(h, "GET", tc.target)
		if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), tc.wantBody) ||
			rec.Header().Get("Cache-Control") != tc.wantCache {
			t.Errorf("GET %s = %d %q (Cache-Control %q), want %d %q (%q)", tc.target, rec.Code, rec.Body.String(),
				rec.Header().Get("Cache-Control"), tc.wantStatus, tc.wantBody, tc.wantCache)
		}
	}
	if ct := get(h, "GET", "/assets/index-3f1c.js").Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("script Content-Type = %q", ct)
	}
	if ct := get(h, "GET", "/deep/link").Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("fallback Content-Type = %q", ct)
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := handler(t)
	for _, target := range []string{"/", "/assets/index-3f1c.js", "/assets/missing.js", "/healthz"} {
		hdr := get(h, "GET", target).Header()
		csp := hdr.Get("Content-Security-Policy")
		if !strings.Contains(csp, "script-src 'self';") || !strings.Contains(csp, "connect-src 'self' https://registry.corp.example;") ||
			// The logout at an OIDC provider is a form posted to the API.
			!strings.HasSuffix(csp, "form-action 'self' https://registry.corp.example") ||
			!strings.Contains(csp, "frame-ancestors 'none'") || hdr.Get("X-Content-Type-Options") != "nosniff" ||
			hdr.Get("Referrer-Policy") != "strict-origin-when-cross-origin" {
			t.Errorf("GET %s: headers %v", target, hdr)
		}
	}
}

func TestConditionalAndMethods(t *testing.T) {
	h := handler(t)
	first := get(h, "GET", "/assets/index-3f1c.js")
	etag := first.Header().Get("ETag")
	if etag == "" || !strings.HasPrefix(etag, `"`) {
		t.Fatalf("ETag = %q", etag)
	}
	if rec := get(h, "GET", "/assets/index-3f1c.js", "If-None-Match", etag); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Errorf("If-None-Match: %d, %d bytes", rec.Code, rec.Body.Len())
	}
	if rec := get(h, "GET", "/somewhere", "If-None-Match", get(h, "GET", "/").Header().Get("ETag")); rec.Code != http.StatusNotModified {
		t.Errorf("fallback If-None-Match: %d", rec.Code)
	}
	if rec := get(h, "HEAD", "/theme.js"); rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != "7" {
		t.Errorf("HEAD: %d, %d bytes, Content-Length %q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"))
	}
	for _, method := range []string{"POST", "PUT", "DELETE", "OPTIONS"} {
		if rec := get(h, method, "/"); rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: %d, Allow %q", method, rec.Code, rec.Header().Get("Allow"))
		}
	}
}

func TestConfigWithoutAPIURL(t *testing.T) {
	h, err := webapp.Handler(app(), webapp.Config{})
	if err != nil {
		t.Fatal(err)
	}
	rec := get(h, "GET", "/config.json")
	if csp := rec.Header().Get("Content-Security-Policy"); rec.Body.String() != `{"apiUrl":""}` || !strings.Contains(csp, "connect-src 'self';") ||
		!strings.HasSuffix(csp, "form-action 'self'") {
		t.Fatalf("config %q, CSP %q", rec.Body.String(), rec.Header().Get("Content-Security-Policy"))
	}
}

// TestRelativeAPIURL checks that an API on the origin of the interface (a relative api-url)
// adds no origin to the CSP: 'self' covers it.
func TestRelativeAPIURL(t *testing.T) {
	h, err := webapp.Handler(app(), webapp.Config{APIURL: "/api"})
	if err != nil {
		t.Fatal(err)
	}
	csp := get(h, "GET", "/").Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "connect-src 'self';") || !strings.HasSuffix(csp, "form-action 'self'") {
		t.Errorf("CSP %q", csp)
	}
}

// built is an interface built with VITE_BASE_PATH=/registry: index.html loads its files there.
func built(base string) fstest.MapFS {
	return fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><link rel="icon" href="` + base + `/logo.svg">` +
			`<script src="` + base + `/theme.js"></script><script type="module" src="` + base + `/assets/index-3f1c.js?v=1"></script>` +
			`<a href="https://example.com/x">x</a><a href="//cdn.example.com/y">y</a>`)},
		"assets/index-3f1c.js": {Data: []byte("console.log(1)")},
		"theme.js":             {Data: []byte("theme()")},
		"logo.svg":             {Data: []byte("<svg/>")},
	}
}

func TestBasePath(t *testing.T) {
	h, err := webapp.Handler(built("/registry"), webapp.Config{APIURL: "https://registry.corp.example", BasePath: "/registry"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		target, wantBody, wantLocation string
		wantStatus                     int
	}{
		{"/registry/", "<!doctype html>", "", http.StatusOK},
		{"/registry/products/orion-cli/v2.0.0", "<!doctype html>", "", http.StatusOK},
		{"/registry/assets/index-3f1c.js", "console.log(1)", "", http.StatusOK},
		{"/registry/theme.js", "theme()", "", http.StatusOK},
		{"/registry/assets/missing.js", "404", "", http.StatusNotFound},
		{"/registry", "", "/registry/", http.StatusMovedPermanently},
		{"/", "", "/registry/", http.StatusMovedPermanently},
		{"/theme.js", "404", "", http.StatusNotFound}, // outside the base path
		{"/registryx/theme.js", "404", "", http.StatusNotFound},
		{"/registry/../theme.js", "404", "", http.StatusNotFound},
		{"/healthz", `{"status":"ok"}`, "", http.StatusOK}, // probes keep the root
		{"/registry/healthz", `{"status":"ok"}`, "", http.StatusOK},
		{"/config.json", `"apiUrl"`, "", http.StatusOK},
		{"/registry/config.json", `"apiUrl"`, "", http.StatusOK},
	} {
		rec := get(h, "GET", tc.target)
		if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), tc.wantBody) || rec.Header().Get("Location") != tc.wantLocation {
			t.Errorf("GET %s = %d %q (Location %q), want %d %q (%q)", tc.target, rec.Code, rec.Body.String(),
				rec.Header().Get("Location"), tc.wantStatus, tc.wantBody, tc.wantLocation)
		}
	}
}

func TestMisplacedFiles(t *testing.T) {
	for _, tc := range []struct {
		name, builtFor, servedUnder string
		want                        []string
	}{
		{"root build at the root", "", "", nil},
		{"base build under its base", "/registry", "/registry", nil},
		{"trailing slash", "/registry", "/registry/", nil},
		{"base build at the root", "/registry", "", []string{"/registry/logo.svg", "/registry/theme.js", "/registry/assets/index-3f1c.js"}},
		{"root build under a base", "", "/registry", []string{"/logo.svg", "/theme.js", "/assets/index-3f1c.js"}},
		{"another base", "/ui", "/registry", []string{"/ui/logo.svg", "/ui/theme.js", "/ui/assets/index-3f1c.js"}},
	} {
		got := webapp.MisplacedFiles(built(tc.builtFor), tc.servedUnder)
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: MisplacedFiles = %v, want %v", tc.name, got, tc.want)
		}
	}
	// A file index.html names but the build lacks is reported too.
	files := built("")
	delete(files, "theme.js")
	if got := webapp.MisplacedFiles(files, ""); strings.Join(got, ",") != "/theme.js" {
		t.Errorf("missing file: %v", got)
	}
}
