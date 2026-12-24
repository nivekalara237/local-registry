package local_registry

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func corsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /products", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "[]") })
	mux.HandleFunc("PUT /p/artifacts/v1/files/a", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusCreated) })
	return corsMiddleware([]string{"https://ui.corp.example", "http://localhost:3000"}, false, mux)
}

func corsRequest(h http.Handler, method, target string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCORSAllowedOrigin(t *testing.T) {
	h := corsHandler()
	rec := corsRequest(h, "GET", "/products", "Origin", "https://ui.corp.example")
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "https://ui.corp.example" ||
		!strings.Contains(rec.Header().Get("Access-Control-Expose-Headers"), "Link") ||
		!strings.Contains(rec.Header().Get("Access-Control-Expose-Headers"), "WWW-Authenticate") || rec.Header().Get("Vary") != "Origin" ||
		rec.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("GET: %d %v", rec.Code, rec.Header())
	}
	if rec := corsRequest(h, "HEAD", "/products", "Origin", "http://localhost:3000"); rec.Header().Get("Access-Control-Allow-Origin") != "http://localhost:3000" {
		t.Fatalf("HEAD: %v", rec.Header())
	}
}

func TestCORSRefusedOrAbsentOrigin(t *testing.T) {
	h := corsHandler()
	for _, origin := range []string{"https://evil.example", "https://ui.corp.example.evil.example", "null"} {
		rec := corsRequest(h, "GET", "/products", "Origin", origin)
		if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Vary") != "Origin" {
			t.Errorf("origin %s: %d %v", origin, rec.Code, rec.Header())
		}
	}
	// Without Origin (curl, localrectl), nothing changes.
	if rec := corsRequest(h, "GET", "/products"); rec.Code != http.StatusOK || rec.Header().Get("Vary") != "" ||
		rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("no origin: %d %v", rec.Code, rec.Header())
	}
	// No CORS configured: the handler is unchanged.
	if rec := corsRequest(corsMiddleware(nil, false, http.NotFoundHandler()), "GET", "/", "Origin", "https://ui.corp.example"); rec.Header().Get("Vary") != "" {
		t.Errorf("no origins: %v", rec.Header())
	}
}

func TestCORSPreflight(t *testing.T) {
	h := corsHandler()
	rec := corsRequest(h, "OPTIONS", "/products", "Origin", "https://ui.corp.example",
		"Access-Control-Request-Method", "GET", "Access-Control-Request-Headers", "range")
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != "https://ui.corp.example" ||
		rec.Header().Get("Access-Control-Allow-Methods") != "GET, HEAD" || !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Range") ||
		!strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Authorization") ||
		rec.Header().Get("Access-Control-Max-Age") != "600" {
		t.Fatalf("preflight GET: %d %v", rec.Code, rec.Header())
	}
	// Uploads are out of reach of a page: the preflight gets no Allow-Origin.
	for _, method := range []string{"PUT", "POST", "DELETE"} {
		rec := corsRequest(h, "OPTIONS", "/p/artifacts/v1/files/a", "Origin", "https://ui.corp.example", "Access-Control-Request-Method", method)
		if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Access-Control-Allow-Methods") != "" {
			t.Errorf("preflight %s: %d %v", method, rec.Code, rec.Header())
		}
	}
	// A simple PUT from a page reaches the route, without CORS headers: the browser hides the answer.
	if rec := corsRequest(h, "PUT", "/p/artifacts/v1/files/a", "Origin", "https://ui.corp.example"); rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("PUT: %v", rec.Header())
	}
	// A preflight from another origin reaches the routes, as before: 405.
	if rec := corsRequest(h, "OPTIONS", "/products", "Origin", "https://evil.example", "Access-Control-Request-Method", "GET"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("foreign preflight: %d", rec.Code)
	}
}

// waitGet polls url until the server answers.
func waitGet(t *testing.T, url string, header ...string) *http.Response {
	t.Helper()
	for range 100 {
		req, _ := http.NewRequest("GET", url, nil)
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		if resp, err := http.DefaultClient.Do(req); err == nil {
			return resp
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s never answered", url)
	return nil
}

func TestServeContextWithWebApp(t *testing.T) {
	apiPort, webPort := freePort(t), freePort(t)
	s := NewLocalRegistryServer(apiPort, "localhost", t.TempDir())
	s.AddRoute("/healthz", "GET", func(context.Context, ...string) any { return map[string]string{"status": "ok"} })
	s.SetCORS([]string{"http://localhost:" + strconv.Itoa(webPort)})
	s.SetWebApp(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "webapp "+r.URL.Path) }), "localhost", webPort)

	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- s.ServeContext(ctx) }()

	resp := waitGet(t, "http://localhost:"+strconv.Itoa(webPort)+"/products/x")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "webapp /products/x" {
		t.Fatalf("webapp: %q", body)
	}
	resp = waitGet(t, "http://localhost:"+strconv.Itoa(apiPort)+"/healthz", "Origin", "http://localhost:"+strconv.Itoa(webPort))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Access-Control-Allow-Origin") == "" {
		t.Fatalf("api: %d %v", resp.StatusCode, resp.Header)
	}

	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("ServeContext = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("servers did not stop")
	}
	for _, port := range []int{apiPort, webPort} { // both ports are released
		ln, err := net.Listen("tcp", net.JoinHostPort("localhost", strconv.Itoa(port)))
		if err != nil {
			t.Fatalf("port %d still in use: %v", port, err)
		}
		ln.Close()
	}
}

// TestServeContextWebAppPortBusy: the API port is released when the interface's is taken.
func TestServeContextWebAppPortBusy(t *testing.T) {
	busy, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	apiPort := freePort(t)
	s := NewLocalRegistryServer(apiPort, "localhost", t.TempDir())
	s.SetWebApp(http.NotFoundHandler(), "localhost", busy.Addr().(*net.TCPAddr).Port)

	err = s.ServeContext(context.Background())
	if err == nil || !strings.Contains(err.Error(), "web interface") {
		t.Fatalf("ServeContext = %v", err)
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("localhost", strconv.Itoa(apiPort)))
	if err != nil {
		t.Fatalf("API port not released: %v", err)
	}
	ln.Close()
}

// failingListener fails at the first Accept, as a server whose socket breaks.
type failingListener struct{ net.Listener }

func (l failingListener) Accept() (net.Conn, error) { return nil, errors.New("socket broken") }

// TestServeAllStopsTheOthers: when a server fails, the other is shut down and the error returned.
func TestServeAllStopsTheOthers(t *testing.T) {
	healthy, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	broken, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	servers := []endpoint{
		{name: "api", server: &http.Server{Handler: http.NotFoundHandler()}, ln: healthy},
		{name: "webapp", server: &http.Server{Handler: http.NotFoundHandler()}, ln: failingListener{broken}},
	}
	done := make(chan error, 1)
	go func() { done <- serveAll(context.Background(), servers, false) }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "webapp server: socket broken") {
			t.Fatalf("serveAll = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serveAll did not stop")
	}
	if _, err := net.Dial("tcp", healthy.Addr().String()); err == nil {
		t.Fatal("the healthy server still accepts connections")
	}
}

func TestQuietWebApp(t *testing.T) {
	for _, tc := range []struct {
		path   string
		status int
		want   bool
	}{
		{"/assets/index-3f1c.js", 200, true},
		{"/assets/index-3f1c.js", 304, true},
		{"/assets/missing.js", 404, false},
		{"/healthz", 200, true},
		{"/registry/assets/index-3f1c.js", 200, true}, // under ui.base-path
		{"/registry/healthz", 200, true},
		{"/registry/products/x", 200, false},
		{"/", 200, false},
		{"/config.json", 200, false},
	} {
		if got := quietWebApp(httptest.NewRequest("GET", tc.path, nil), tc.status); got != tc.want {
			t.Errorf("%s %d: quiet = %v", tc.path, tc.status, got)
		}
	}
}
