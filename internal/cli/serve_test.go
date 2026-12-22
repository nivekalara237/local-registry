package cli

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	localregistry "github.com/nivekalara237/local-registry"
	"github.com/nivekalara237/local-registry/internal/storage"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setup points the global args at a temp asset root and returns the server's routes.
func setup(t *testing.T) (string, http.Handler) {
	t.Helper()
	root := t.TempDir()
	bins := filepath.Join(root, "bin.local/assets/binaries/gitlab")
	writeFile(t, filepath.Join(bins, "artifacts.json"), `{"version":"latest"}`)
	writeFile(t, filepath.Join(bins, "v0.1.0/artifacts.json"), `{"version":"v0.1.0"}`)
	writeFile(t, filepath.Join(bins, "v0.1.0/metadata.json"), `{"project_name":"tool"}`)
	writeFile(t, filepath.Join(bins, "v0.1.0/tool_0.1.0_checksums.txt"), "abc  tool_linux\n")
	// A version only in the legacy tree, which /releases also reads.
	writeFile(t, filepath.Join(root, "assets/binaries/gitlab/v0.0.9/tool.checksum.txt"), "abc")
	writeFile(t, filepath.Join(root, "assets/binaries/gitlab/v0.0.9/tool_linux"), "BIN")

	old := args
	args = arguments{port: 0, addr: "localhost", absAsset: root, storage: storageArguments{stype: "disk", staging: "local"}}
	t.Cleanup(func() { args = old })
	s, err := newServer()
	if err != nil {
		t.Fatal(err)
	}
	return root, s.Handler()
}

func get(t *testing.T, h http.Handler, method, target string, into any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s %s: status = %d", method, target, rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("%s %s: Content-Type = %q", method, target, ct)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
		t.Fatalf("%s %s: %v (body %q)", method, target, err, rec.Body.String())
	}
}

func TestVersionedArtifacts(t *testing.T) {
	_, h := setup(t)
	tests := []struct{ target, want string }{
		{"/gitlab/artifacts/v0.1.0", "v0.1.0"},
		{"/gitlab/artifacts/latest", "latest"},
	}
	for _, tt := range tests {
		var body map[string]string
		get(t, h, http.MethodGet, tt.target, &body)
		if body["version"] != tt.want {
			t.Fatalf("%s: body = %v", tt.target, body)
		}
	}
}

func TestArtifactsWithoutVersionIsLatest(t *testing.T) {
	_, h := setup(t)

	var body map[string]string
	get(t, h, http.MethodGet, "/gitlab/artifacts", &body)
	if body["version"] != "latest" {
		t.Fatalf("body = %v", body)
	}
}

func TestErrorsAreJSON(t *testing.T) {
	root, h := setup(t)
	writeFile(t, filepath.Join(root, "bin.local/assets/binaries/gitlab/v0.2.0/artifacts.json"), "{not json")

	tests := []struct {
		method, target string
		status         int
	}{
		{http.MethodGet, "/gitlab/artifacts/v9.9.9", http.StatusNotFound},
		{http.MethodGet, "/github/artifacts", http.StatusNotFound},
		{http.MethodGet, "/..%2F..%2F..%2Fx/artifacts/v0.1.0", http.StatusNotFound},
		{http.MethodGet, "/gitlab/artifacts/..%2F..", http.StatusNotFound},
		{http.MethodGet, "/gitlab/artifacts/v0.2.0", http.StatusInternalServerError},
		{http.MethodGet, "/artifacts/metadatas/gitlab", http.StatusNotFound}, // latest is not v0.1.0
		{http.MethodGet, "/artifacts/metadatas/gitlab?version=v9.9.9", http.StatusNotFound},
		{http.MethodGet, "/artifacts/metadatas/..%2F..?version=v0.1.0", http.StatusNotFound},
		{http.MethodPost, "/releases/gitlab/v9.9.9", http.StatusNotFound},
		{http.MethodPost, "/releases/gitlab/..%2F..", http.StatusNotFound},
		{http.MethodPost, "/releases/v9.9.9", http.StatusNotFound},
		{http.MethodPost, "/releases/..%2F..", http.StatusNotFound},
	}
	for _, tt := range tests {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.target, nil))
		if rec.Code != tt.status {
			t.Fatalf("%s %s: status = %d, want %d", tt.method, tt.target, rec.Code, tt.status)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == "" {
			t.Fatalf("%s %s: body = %q", tt.method, tt.target, rec.Body.String())
		}
	}
}

func TestAllArtifactsMissingRoot(t *testing.T) {
	root, h := setup(t)
	if err := os.RemoveAll(filepath.Join(root, "bin.local")); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/artifacts/all", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestAllArtifacts(t *testing.T) {
	_, h := setup(t)

	var body []map[string]string
	get(t, h, http.MethodGet, "/artifacts/all", &body)

	byProvider := map[string]map[string]string{}
	for _, e := range body {
		byProvider[e["provider"]] = e
	}
	if len(body) != 2 || len(byProvider) != 2 {
		t.Fatalf("body = %v", body)
	}
	if got := byProvider["gitlab"]["artifacts_json"]; got != `{"version":"latest"}` {
		t.Fatalf("gitlab artifacts_json = %q", got)
	}
	v := byProvider["v0.1.0"]
	if v["artifacts_json"] != `{"version":"v0.1.0"}` || v["metadata_json"] != `{"project_name":"tool"}` || v["checksums_text"] != "abc  tool_linux\n" {
		t.Fatalf("v0.1.0 entry = %v", v)
	}
}

// The release routes are wired; their behaviour is tested in the library (release_test.go).
func TestReleaseRoutes(t *testing.T) {
	_, h := setup(t)

	var rel localregistry.Release
	get(t, h, http.MethodPost, "/releases/gitlab/v0.1.0", &rel)
	if rel.TagName != "v0.1.0" || len(rel.Assets) != 3 || rel.Assets[2].Name != "tool_0.1.0_checksums.txt" || !rel.Assets[2].IsChecksum {
		t.Fatalf("published release = %+v", rel)
	}
	get(t, h, http.MethodPost, "/releases/v0.0.9", &rel) // deprecated route, legacy tree of gitlab
	if rel.TagName != "v0.0.9" || len(rel.Assets) != 2 {
		t.Fatalf("legacy release = %+v", rel)
	}
	for _, a := range rel.Assets {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, a.URL, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", a.URL, rec.Code)
		}
	}
	var meta map[string]any
	get(t, h, http.MethodGet, "/artifacts/metadatas/gitlab?version=v0.1.0", &meta)
	if meta["project_name"] != "tool" {
		t.Fatalf("metadata = %v", meta)
	}
}

func TestNewLayout(t *testing.T) {
	root := t.TempDir()
	l, err := newLayout(storageArguments{stype: "disk", staging: "local"}, root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := l.Staging().Put(ctx, "bin.local/.uploads/p/v/a", strings.NewReader("a"), 1, storage.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "bin.local/.uploads/p/v/a")); err != nil {
		t.Fatalf("staging is not the asset path: %v", err)
	}
	if got, err := l.Store().Get(ctx, "bin.local/.uploads/p/v/a"); err != nil || string(got) != "a" {
		t.Fatalf("store and staging differ on disk: %q, %v", got, err)
	}
	// An s3 storage that cannot be reached stops the server (exit 1, not a usage error).
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_MAX_ATTEMPTS", "1")
	s3 := storageArguments{stype: "s3", staging: "remote", bucket: "b"}
	s3.s3.region, s3.s3.endpoint, s3.s3.pathStyle = "us-east-1", "http://127.0.0.1:1", true
	_, err = newLayout(s3, root)
	if err == nil || !strings.Contains(err.Error(), "storage-type s3: s3: bucket b is not reachable") {
		t.Fatalf("newLayout on an unreachable s3 = %v", err)
	}
	if _, ok := errors.AsType[usageError](err); ok {
		t.Fatal("an unreachable s3 is a usage error")
	}
}

func TestLayoutForObjectStorage(t *testing.T) {
	root := t.TempDir()
	bucket := localregistry.NewDiskBackend(t.TempDir()) // stands for an s3 bucket

	l := layoutFor(storageArguments{stype: "s3", staging: "remote", cacheTTL: time.Minute}, root, bucket)
	if l.Store() != bucket || l.Staging() != bucket {
		t.Fatal("remote staging: store and staging must be the same bucket")
	}

	l = layoutFor(storageArguments{stype: "s3", staging: "local"}, root, bucket)
	if l.Store() != bucket || l.Staging() == bucket {
		t.Fatal("local staging: the staging must not be the bucket")
	}
	ctx := t.Context()
	if err := l.Staging().Put(ctx, "bin.local/.uploads/p/v/a", strings.NewReader("a"), 1, storage.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "bin.local/.uploads/p/v/a")); err != nil {
		t.Fatalf("local staging is not the asset path: %v", err)
	}
}

func TestDebugWrapsBackends(t *testing.T) {
	root := t.TempDir()
	defer func(a arguments) { args = a }(args)
	args.debug = false
	l, err := newLayout(storageArguments{stype: "disk", staging: "local"}, root)
	if err != nil {
		t.Fatal(err)
	}
	if storage.Name(l.Store()) != "storage" {
		t.Fatal("backend wrapped without --debug")
	}

	args.debug = true
	if l, err = newLayout(storageArguments{stype: "disk", staging: "local"}, root); err != nil {
		t.Fatal(err)
	}
	if storage.Name(l.Store()) != "disk" || l.Store() != l.Staging() {
		t.Fatal("disk: store and staging must be one wrapped backend")
	}
	if _, ok := l.Store().(storage.Renamer); !ok {
		t.Fatal("disk: Rename lost")
	}
	bucket := localregistry.NewDebugBackend(localregistry.NewDiskBackend(t.TempDir()), "s3")
	l = layoutFor(storageArguments{stype: "s3", staging: "local"}, root, bucket)
	if storage.Name(l.Store()) != "s3" || storage.Name(l.Staging()) != "disk" {
		t.Fatalf("names = %q, %q", storage.Name(l.Store()), storage.Name(l.Staging()))
	}
}

// signingBucket stands for an s3 bucket that signs URLs.
type signingBucket struct{ localregistry.Backend }

func (signingBucket) Caps() storage.Capabilities { return storage.Capabilities{SignedURL: true} }

func (signingBucket) SignedURL(context.Context, string, string, time.Duration) (string, error) {
	return "https://bucket.example/k", nil
}

func TestLayoutForRedirectDownloads(t *testing.T) {
	root := t.TempDir()
	bucket := signingBucket{localregistry.NewDiskBackend(t.TempDir())}
	s := storageArguments{stype: "s3", staging: "remote", downloads: "redirect", signedTTL: 15 * time.Minute}
	if got := layoutFor(s, root, bucket).SignedDownloadTTL(); got != 15*time.Minute {
		t.Fatalf("redirect: ttl = %s", got)
	}
	s.downloads = "proxy"
	if got := layoutFor(s, root, bucket).SignedDownloadTTL(); got != 0 {
		t.Fatalf("proxy: ttl = %s", got)
	}
	// Under --debug the bucket is wrapped: it still signs.
	defer func(a arguments) { args = a }(args)
	args.debug = true
	s.downloads = "redirect"
	if got := layoutFor(s, root, localregistry.NewDebugBackend(bucket, "s3")).SignedDownloadTTL(); got != 15*time.Minute {
		t.Fatalf("redirect under --debug: ttl = %s", got)
	}
}

func TestIsLoopback(t *testing.T) {
	for addr, want := range map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true, "0.0.0.0": false, "192.168.1.10": false, "": false} {
		if got := isLoopback(addr); got != want {
			t.Errorf("isLoopback(%q) = %v", addr, got)
		}
	}
}

func TestLimitZeroMeansNoLimit(t *testing.T) {
	if limit(int64(0)) != -1 || limit(0) != -1 || limit(time.Duration(0)) != -1 {
		t.Fatal("0 must map to -1 (no limit)")
	}
	if limit(int64(5)) != 5 || limit(time.Hour) != time.Hour {
		t.Fatal("non-zero values must pass through")
	}
}

func TestHealthz(t *testing.T) {
	_, h := setup(t)
	var body map[string]string
	get(t, h, http.MethodGet, "/healthz", &body)
	if body["status"] != "ok" {
		t.Fatalf("body = %v", body)
	}
}

// s3Env makes the AWS SDK use test credentials, no profile and a single attempt.
func s3Env(t *testing.T) {
	t.Helper()
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_MAX_ATTEMPTS", "1")
}

func TestNewLayoutS3(t *testing.T) {
	s3Env(t)
	// An endpoint that answers every request: HeadBucket succeeds.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	defer func(a arguments) { args = a }(args)
	args.debug = true
	s := storageArguments{stype: "s3", staging: "remote", bucket: "b", downloads: "redirect", signedTTL: time.Minute}
	s.s3.region, s.s3.endpoint, s.s3.pathStyle = "us-east-1", srv.URL, true
	l, err := newLayout(s, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if storage.Name(l.Store()) != "s3" || l.Store() != l.Staging() || l.SignedDownloadTTL() != time.Minute {
		t.Fatalf("layout: store %q, ttl %s", storage.Name(l.Store()), l.SignedDownloadTTL())
	}
}

func TestNewServer(t *testing.T) {
	defer func(a arguments) { args = a }(args)
	dir := t.TempDir()
	args = arguments{absAsset: dir, addr: "localhost", port: 8077, auditLog: filepath.Join(dir, "audit.log"),
		storage: storageArguments{stype: "disk", staging: "local", downloads: "proxy"}}
	if _, err := newServer(); err != nil {
		t.Fatal(err)
	}
	bad := args
	bad.tlsCert, bad.tlsKey = filepath.Join(dir, "none.pem"), filepath.Join(dir, "none.key")
	args = bad
	if _, err := newServer(); err == nil {
		t.Fatal("newServer with a missing certificate")
	}
	bad.tlsCert, bad.tlsKey = "", ""
	bad.auditLog = filepath.Join(dir, "audit.log", "under-a-file") // its directory is a file
	if err := os.WriteFile(filepath.Join(dir, "audit.log"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	args = bad
	if _, err := newServer(); err == nil {
		t.Fatal("newServer with an audit log that cannot be opened")
	}

	// serveRegistry turns the debug level on before it builds the server, and stops on its error.
	defer slog.SetLogLoggerLevel(slog.LevelInfo)
	broken := arguments{absAsset: dir, debug: true, storage: storageArguments{stype: "nfs"}}
	var stderr strings.Builder
	if err := serveRegistry(broken, &stderr); err == nil {
		t.Fatal("serveRegistry with an unknown storage-type")
	}
	if !slog.Default().Enabled(context.Background(), slog.LevelDebug) {
		t.Fatal("--debug did not turn the debug level on")
	}
	if !strings.Contains(stderr.String(), "upload is disabled") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestNewServerUploadSessions(t *testing.T) {
	defer func(a arguments) { args = a }(args)
	dir := t.TempDir()
	args = arguments{absAsset: dir, addr: "localhost", port: 8077, uploadToken: "secret", maxUploadMB: 5,
		uploadPartMB: 8, maxChunkedUploadMB: 1000, maxUploadSessions: 3,
		storage: storageArguments{stype: "disk", staging: "local", downloads: "proxy"}}
	server, err := newServer()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/capabilities", nil))
	var res struct {
		Uploads map[string]any `json:"uploads"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Uploads["sessions"] != true || res.Uploads["part_size"] != float64(8<<20) ||
		res.Uploads["max_file_size"] != float64(1000<<20) || res.Uploads["max_simple_file_size"] != float64(5<<20) {
		t.Fatalf("capabilities = %s", rec.Body)
	}
}

func TestLogStorage(t *testing.T) {
	var buf strings.Builder
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)
	logStorage(storageArguments{stype: "s3", staging: "remote", downloads: "redirect"}, 1024)
	if !strings.Contains(buf.String(), "type=s3 staging=remote downloads=redirect") ||
		!strings.Contains(buf.String(), "min-free-mb only covers bin.local/.uploads-tmp") {
		t.Fatalf("logs:\n%s", buf.String())
	}
}

func TestLivez(t *testing.T) {
	_, h := setup(t)
	for _, target := range []string{"/healthz", "/livez"} {
		var body map[string]string
		get(t, h, "GET", target, &body)
		if body["status"] != "ok" {
			t.Errorf("%s = %v", target, body)
		}
	}
}
