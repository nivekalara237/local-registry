package cli

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// withBundledWebApp makes this binary hold an interface for the test.
func withBundledWebApp(t *testing.T) {
	t.Helper()
	files := fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}, "assets/a.js": {Data: []byte("a")}}
	saved := bundledWebApp
	bundledWebApp = func() (fs.FS, bool) { return files, true }
	t.Cleanup(func() { bundledWebApp = saved })
}

// serveWithConfig runs serve with a configuration file holding content and the asset path.
func serveWithConfig(t *testing.T, content string, argv ...string) cliResult {
	t.Helper()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	writeFile(t, cfg, "asset-path: "+dir+"\n"+content)
	return runCLI(t, append([]string{"serve", "--config", cfg}, argv...)...)
}

// withoutBundledWebApp makes this binary hold no interface, even when built with -tags webapp.
func withoutBundledWebApp(t *testing.T) {
	t.Helper()
	saved := bundledWebApp
	bundledWebApp = func() (fs.FS, bool) { return nil, false }
	t.Cleanup(func() { bundledWebApp = saved })
}

// TestServerOnlyBuild: without an embedded interface, the server starts alone whatever ui.* says.
func TestServerOnlyBuild(t *testing.T) {
	cleanEnv(t)
	withoutBundledWebApp(t)
	for _, content := range []string{"", "ui:\n  enable: true\n  port: 8077\n"} { // even a port clash is ignored
		r := serveWithConfig(t, content)
		if r.code != 0 || r.served.ui.active || r.served.ui.reason != uiNotBundled || r.served.corsOrigins != nil {
			t.Fatalf("%q: code %d, ui %+v, cors %v, %s", content, r.code, r.served.ui, r.served.corsOrigins, r.stderr)
		}
	}
	// A server-only build can still let an interface deployed elsewhere read the API.
	r := serveWithConfig(t, "cors:\n  allowed-origins: [\"https://ui.corp.example/\"]\n")
	if r.code != 0 || !slices.Equal(r.served.corsOrigins, []string{"https://ui.corp.example"}) {
		t.Fatalf("cors: %d %v %s", r.code, r.served.corsOrigins, r.stderr)
	}
}

func TestStandaloneDefaults(t *testing.T) {
	cleanEnv(t)
	withBundledWebApp(t)
	r := serveWithConfig(t, "")
	if r.code != 0 {
		t.Fatalf("code %d: %s", r.code, r.stderr)
	}
	u := r.served.ui
	if !u.active || u.host != "localhost" || u.port != 3000 || u.publicURL != "http://localhost:3000" ||
		u.apiURL != "http://localhost:8077" || !slices.Equal(r.served.corsOrigins, []string{"http://localhost:3000"}) {
		t.Fatalf("defaults: %+v, cors %v", u, r.served.corsOrigins)
	}

	// Listening on every address: the browser URL uses localhost; public-url is the API URL.
	r = serveWithConfig(t, "address: 0.0.0.0\npublic-url: https://registry.corp.example/\n")
	if u := r.served.ui; r.code != 0 || u.host != "0.0.0.0" || u.publicURL != "http://localhost:3000" || u.apiURL != "https://registry.corp.example" {
		t.Fatalf("0.0.0.0: %d %+v %s", r.code, r.served.ui, r.stderr)
	}
}

func TestStandaloneSettings(t *testing.T) {
	cleanEnv(t)
	withBundledWebApp(t)
	r := serveWithConfig(t, `ui:
  host: 127.0.0.1
  port: 3100
  public-url: https://ui.corp.example/
  api-url: https://api.corp.example/registry/
cors:
  allowed-origins:
    - https://ui.corp.example
    - http://localhost:5173
`)
	u := r.served.ui
	if r.code != 0 || !u.active || u.host != "127.0.0.1" || u.port != 3100 || u.publicURL != "https://ui.corp.example" ||
		u.apiURL != "https://api.corp.example/registry" ||
		!slices.Equal(r.served.corsOrigins, []string{"https://ui.corp.example", "http://localhost:5173"}) {
		t.Fatalf("code %d, ui %+v, cors %v, %s", r.code, u, r.served.corsOrigins, r.stderr)
	}
	// An explicit empty list: no origin at all, not even the interface's.
	r = serveWithConfig(t, "cors:\n  allowed-origins: []\n")
	if r.code != 0 || len(r.served.corsOrigins) != 0 || r.served.corsOrigins == nil {
		t.Fatalf("empty list: %v", r.served.corsOrigins)
	}
	// TLS: the default URLs are https.
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem")
	writeFile(t, cert, "x")
	writeFile(t, key, "x")
	r = serveWithConfig(t, "tls-cert: "+cert+"\ntls-key: "+key+"\n")
	if u := r.served.ui; r.code != 0 || u.publicURL != "https://localhost:3000" || u.apiURL != "https://localhost:8077" {
		t.Fatalf("tls: %d %+v %s", r.code, u, r.stderr)
	}
}

func TestBasePathSetting(t *testing.T) {
	cleanEnv(t)
	withBundledWebApp(t)
	for _, tc := range []struct{ value, want string }{
		{"", ""},
		{"/", ""},
		{"registry", "/registry"},
		{"/registry", "/registry"},
		{"/registry/", "/registry"},
		{"tools/registry-ui", "/tools/registry-ui"},
		{"v1.0~beta_x", "/v1.0~beta_x"},
	} {
		r := serveWithConfig(t, "ui:\n  base-path: \""+tc.value+"\"\n")
		if r.code != 0 || r.served.ui.basePath != tc.want || !r.served.ui.active {
			t.Errorf("%q: code %d, base path %q, want %q, %s", tc.value, r.code, r.served.ui.basePath, tc.want, r.stderr)
		}
	}
	// The browser origin and the CORS origin never carry the base path.
	r := serveWithConfig(t, "ui:\n  base-path: /registry\n")
	if r.served.ui.publicURL != "http://localhost:3000" || r.served.corsOrigins[0] != "http://localhost:3000" {
		t.Errorf("origins: %+v %v", r.served.ui, r.served.corsOrigins)
	}
	for _, bad := range []string{"/a/../b", "/./a", "a//b", "/my registry", "/a?b=1", "/a#b", "/é"} {
		r := serveWithConfig(t, "ui:\n  base-path: \""+bad+"\"\n")
		if r.code != 2 || !strings.Contains(r.stderr, "ui.base-path") {
			t.Errorf("%q: code %d, stderr %s", bad, r.code, r.stderr)
		}
	}
}

func TestDisableUI(t *testing.T) {
	cleanEnv(t)
	withBundledWebApp(t)
	for _, tc := range []struct {
		name, content string
		argv          []string
		reason        string
	}{
		{"flag", "", []string{"--disable-ui"}, "disabled by --disable-ui"},
		{"flag in the file", "disable-ui: true\n", nil, "disabled by --disable-ui"},
		{"ui.enable false", "ui:\n  enable: false\n", nil, "disabled by ui.enable: false"},
		{"flag beats ui.enable", "ui:\n  enable: true\n", []string{"--disable-ui=true"}, "disabled by --disable-ui"},
	} {
		r := serveWithConfig(t, tc.content, tc.argv...)
		if r.code != 0 || r.served.ui.active || r.served.ui.reason != tc.reason || r.served.corsOrigins != nil {
			t.Errorf("%s: code %d, ui %+v, cors %v, %s", tc.name, r.code, r.served.ui, r.served.corsOrigins, r.stderr)
		}
	}
	t.Setenv("LOCAL_REGISTRY_DISABLE_UI", "true")
	if r := serveWithConfig(t, ""); r.code != 0 || r.served.ui.active {
		t.Fatalf("env: %+v", r.served.ui)
	}
}

func TestUISettingErrors(t *testing.T) {
	cleanEnv(t)
	withBundledWebApp(t)
	for _, tc := range []struct{ content, want string }{
		{"ui:\n  port: 8077\n", "ui.port 8077 is the port of the API"},
		{"ui:\n  port: 0\n", "ui.port 0 is out of range"},
		{"ui:\n  port: 70000\n", "ui.port 70000 is out of range"},
		{"ui:\n  port: abc\n", "ui.port"},
		{"ui:\n  enable: maybe\n", "ui.enable"},
		{"ui:\n  public-url: ui.corp.example\n", "ui.public-url"},
		{"ui:\n  public-url: https://ui.corp.example/app\n", "ui.public-url"},
		{"ui:\n  api-url: ftp://registry.corp.example\n", "ui.api-url"},
		{"ui:\n  api-url: https://registry.corp.example/?a=1\n", "ui.api-url"},
		{"cors:\n  allowed-origins: [\"*\"]\n", "cors.allowed-origins"},
		{"cors:\n  allowed-origins: [https://ui.corp.example/path]\n", "cors.allowed-origins"},
		{"cors:\n  allowed-origins: [\"https://u:p@ui.corp.example\"]\n", "cors.allowed-origins"},
		{"ui:\n  colour: blue\n", `unknown setting "ui.colour"`},
		{"cors:\n  allowed-methods: [PUT]\n", `unknown setting "cors.allowed-methods"`},
	} {
		r := serveWithConfig(t, tc.content)
		if r.code != 2 || !strings.Contains(r.stderr, tc.want) {
			t.Errorf("%q: code %d, stderr %s", tc.content, r.code, r.stderr)
		}
	}
	// ui.* is read from the file only: no flag.
	if r := serveWithConfig(t, "", "--ui-port", "3100"); r.code != 2 {
		t.Errorf("--ui-port accepted: %d", r.code)
	}
}

func TestConfigCommandShowsMode(t *testing.T) {
	cleanEnv(t)
	withoutBundledWebApp(t)
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	writeFile(t, cfg, "asset-path: "+dir+"\nui:\n  port: 3100\n")

	r := runCLI(t, "config", "--config", cfg)
	if r.code != 0 || !strings.Contains(r.stdout, "server-only") || !strings.Contains(r.stdout, uiNotBundled) ||
		!strings.Contains(r.stdout, "ui.port") || !strings.Contains(r.stdout, "3100") {
		t.Fatalf("server-only: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	withBundledWebApp(t)
	r = runCLI(t, "config", "--config", cfg)
	if r.code != 0 || !strings.Contains(r.stdout, "standalone") || !strings.Contains(r.stdout, "http://localhost:3100") ||
		!strings.Contains(r.stdout, "cors.allowed-origins") {
		t.Fatalf("standalone: %d\n%s", r.code, r.stdout)
	}
}

// TestNewServerWithWebApp: the interface is wired only when it is active, and an interface
// that cannot be served stops the start.
func TestNewServerWithWebApp(t *testing.T) {
	defer func(a arguments) { args = a }(args)
	dir := t.TempDir()
	base := arguments{absAsset: dir, addr: "localhost", port: 8077, auditLog: filepath.Join(dir, "audit.log"),
		storage: storageArguments{stype: "disk", staging: "local", downloads: "proxy"}}

	withBundledWebApp(t)
	args = base
	args.ui = uiArguments{active: true, host: "localhost", port: 3000, apiURL: "http://localhost:8077"}
	if _, err := newServer(); err != nil {
		t.Fatalf("standalone: %v", err)
	}

	bundledWebApp = func() (fs.FS, bool) { return fstest.MapFS{".gitkeep": {}}, true }
	if _, err := newServer(); err == nil || !strings.Contains(err.Error(), "index.html") {
		t.Fatalf("incomplete interface: %v", err)
	}
	args = base // inactive: the files are not even read
	if _, err := newServer(); err != nil {
		t.Fatalf("server-only: %v", err)
	}
}
