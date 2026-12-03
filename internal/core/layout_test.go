package core

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/nivekalara237/local-registry/internal/storage"
)

func TestLayoutPaths(t *testing.T) {
	l := NewLayout("/srv")
	bins := filepath.FromSlash("/srv/bin.local/assets/binaries")

	if got := l.AssetsDir(); got != filepath.FromSlash("/srv/bin.local/assets") {
		t.Fatalf("AssetsDir = %q", got)
	}
	tests := []struct {
		name string
		got  func() (string, error)
		want string
	}{
		{"product", func() (string, error) { return l.ProductDir("gitlab") }, bins + "/gitlab"},
		{"version", func() (string, error) { return l.VersionDir("gitlab", "v0.1.0") }, bins + "/gitlab/v0.1.0"},
		{"latest", func() (string, error) { return l.ArtifactsFile("gitlab", "latest") }, bins + "/gitlab/artifacts.json"},
		{"no version", func() (string, error) { return l.ArtifactsFile("gitlab", "") }, bins + "/gitlab/artifacts.json"},
		{"versioned", func() (string, error) { return l.ArtifactsFile("gitlab", "v0.1.0") }, bins + "/gitlab/v0.1.0/artifacts.json"},
	}
	for _, tt := range tests {
		got, err := tt.got()
		if err != nil || got != filepath.FromSlash(tt.want) {
			t.Fatalf("%s: got %q, %v; want %q", tt.name, got, err, tt.want)
		}
	}
}

func TestLayoutRejectsUnsafeNames(t *testing.T) {
	l := NewLayout("/srv")
	for _, bad := range []string{"", ".", "..", "../x", "a/b", `a\b`, "a b"} {
		if _, err := l.ProductDir(bad); !errors.Is(err, ErrNotFound) {
			t.Fatalf("ProductDir(%q) err = %v", bad, err)
		}
		if bad != "" {
			if _, err := l.ArtifactsFile("gitlab", bad); !errors.Is(err, ErrNotFound) {
				t.Fatalf("ArtifactsFile(gitlab, %q) err = %v", bad, err)
			}
		}
	}
}

func TestIsPublicFile(t *testing.T) {
	tests := map[string]bool{
		"bin.local/assets/binaries/gitlab/v1/tool.tar.gz": true,
		"bin.local/assets/binaries/gitlab/artifacts.json": true,
		"assets/binaries/gitlab/v1/tool":                  true,
		"bin.local/assets":                                false, // the directory itself
		"bin.local/assetsX/tool":                          false,
		"bin.local/.uploads/gitlab/v1/tool":               false,
		"bin.local/.uploads-tmp/upload-1":                 false,
		"bin.local/assets/.git/config":                    false,
		"bin.local/assets/binaries/gitlab/.tmp-1":         false,
		"assets/../bin.local/.uploads/x":                  false,
		"bin.local/assets//tool":                          false,
		"/bin.local/assets/tool":                          false,
		"main.go":                                         false,
		".env":                                            false,
		"":                                                false,
	}
	for name, want := range tests {
		if got := IsPublicFile(name); got != want {
			t.Errorf("IsPublicFile(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestLayoutKeys(t *testing.T) {
	l := NewLayout("/srv")
	if l.AssetsKey() != "bin.local/assets" || l.BinariesKey() != "bin.local/assets/binaries" || l.UploadsKey() != "bin.local/.uploads" {
		t.Fatalf("keys = %q, %q, %q", l.AssetsKey(), l.BinariesKey(), l.UploadsKey())
	}
	tests := []struct {
		name string
		got  func() (string, error)
		want string
	}{
		{"product", func() (string, error) { return l.ProductKey("gitlab") }, "bin.local/assets/binaries/gitlab"},
		{"version", func() (string, error) { return l.VersionKey("gitlab", "v1") }, "bin.local/assets/binaries/gitlab/v1"},
		{"latest", func() (string, error) { return l.ArtifactsKey("gitlab", "latest") }, "bin.local/assets/binaries/gitlab/artifacts.json"},
		{"versioned", func() (string, error) { return l.ArtifactsKey("gitlab", "v1") }, "bin.local/assets/binaries/gitlab/v1/artifacts.json"},
		{"staging", func() (string, error) { return l.StagingKey("gitlab", "v1") }, "bin.local/.uploads/gitlab/v1"},
	}
	for _, tt := range tests {
		if got, err := tt.got(); err != nil || got != tt.want {
			t.Errorf("%s: got %q, %v; want %q", tt.name, got, err, tt.want)
		}
	}
	if got := l.LegacyVersionKey("gitlab", "v1"); got != "assets/binaries/gitlab/v1" {
		t.Errorf("LegacyVersionKey = %q", got)
	}
	for _, bad := range []string{"", "..", "a/b"} {
		if _, err := l.VersionKey("gitlab", bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("VersionKey(%q) err = %v", bad, err)
		}
		if _, err := l.ArtifactsKey(bad, "v1"); !errors.Is(err, ErrNotFound) {
			t.Errorf("ArtifactsKey(%q) err = %v", bad, err)
		}
		if _, err := l.StagingKey(bad, "v1"); !errors.Is(err, ErrNotFound) {
			t.Errorf("StagingKey(%q) err = %v", bad, err)
		}
	}
	// Every local path is its key under the asset path.
	if l.Root() != "/srv" || l.BinariesDir() != filepath.FromSlash("/srv/bin.local/assets/binaries") ||
		l.UploadsDir() != filepath.FromSlash("/srv/bin.local/.uploads") {
		t.Errorf("dirs = %q, %q, %q", l.Root(), l.BinariesDir(), l.UploadsDir())
	}
	if dir, err := l.StagingDir("gitlab", "v1"); err != nil || dir != filepath.FromSlash("/srv/bin.local/.uploads/gitlab/v1") {
		t.Errorf("StagingDir = %q, %v", dir, err)
	}
}

func TestLayoutBackends(t *testing.T) {
	l := NewLayout(t.TempDir())
	if l.Store() == nil || l.Store() != l.Staging() {
		t.Fatal("NewLayout must use one disk backend for both roles")
	}
	store, staging := storage.NewDisk(t.TempDir()), storage.NewDisk(t.TempDir())
	l = NewLayoutWith("/srv", store, staging)
	if l.Store() != store || l.Staging() != staging || l.Root() != "/srv" {
		t.Fatalf("NewLayoutWith = %+v", l)
	}
	if got := l.UploadTmpDir(); got != filepath.FromSlash("/srv/bin.local/.uploads-tmp") {
		t.Fatalf("UploadTmpDir = %q, want it on the asset path", got)
	}
}

func TestValidPath(t *testing.T) {
	for s, want := range map[string]bool{
		"a": true, "a/b.c": true, "a/b/": true, "a-b_c.d/e": true,
		"": false, "/a": false, "a//b": false, "a/../b": false, "./a": false, "a/.": false, "a b": false, "a\\b": false,
	} {
		if got := ValidPath(s); got != want {
			t.Errorf("ValidPath(%q) = %v, want %v", s, got, want)
		}
	}
}
