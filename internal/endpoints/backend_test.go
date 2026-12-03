package endpoints_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/core"
	"github.com/nivekalara237/local-registry/internal/endpoints"
	regfs "github.com/nivekalara237/local-registry/internal/fs"
	"github.com/nivekalara237/local-registry/internal/storage"
	"github.com/nivekalara237/local-registry/internal/testutil"
)

// objectStore hides the Rename of a DiskBackend: the routes see a backend without directories
// to move, as an object store (S3, GCS…) is.
type objectStore struct{ storage.AbstractBackend }

func (objectStore) Caps() storage.Capabilities { return storage.Capabilities{} }

// backendLayouts are the store/staging combinations the routes must work with, unchanged.
func backendLayouts(t *testing.T, root string) map[string]core.Layout {
	store, staging := t.TempDir(), t.TempDir()
	remote := objectStore{storage.NewDisk(store)}
	return map[string]core.Layout{
		"disk":                         core.NewLayout(root),
		"object store, remote staging": core.NewLayoutWith(root, remote, remote),
		"object store, local staging":  core.NewLayoutWith(root, remote, storage.NewDisk(staging)),
	}
}

func TestRoutesOnEveryBackend(t *testing.T) {
	for name := range backendLayouts(t, t.TempDir()) {
		t.Run(name, func(t *testing.T) {
			root, reg := testutil.NewRegistry(t)
			reg.Layout = backendLayouts(t, root)[name]
			l := reg.Layout
			endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{Token: testutil.TestToken})
			endpoints.AddReleaseRoutes(reg, "")
			endpoints.AddProductRoutes(reg)
			h := reg.Mux
			files := testutil.Release()

			testutil.PutAll(t, h, "v0.1.0", files)
			testutil.PublishOK(t, h, "/gitlab/artifacts/v0.1.0/publish?latest=true")

			ctx := context.Background()
			final, _ := l.VersionKey("gitlab", "v0.1.0")
			got, err := l.Store().Get(ctx, final+"/tool_0.1.0_linux_amd64.tar.gz")
			if err != nil || string(got) != files["tool_0.1.0_linux_amd64.tar.gz"] {
				t.Fatalf("published file = %q, %v", got, err)
			}
			staging, _ := l.StagingKey("gitlab", "v0.1.0")
			if ok, err := storage.DirExists(ctx, l.Staging(), staging); err != nil || ok {
				t.Fatalf("staged version left after publish: %v, %v", ok, err)
			}
			if _, err := os.Stat(filepath.Join(root, "bin.local", "assets")); name != "disk" && err == nil {
				t.Fatal("published files landed on the asset path instead of the store")
			}

			for _, c := range []struct {
				method, target string
				want           int
			}{
				{"GET", "/gitlab/artifacts/v0.1.0/files/tool_0.1.0_linux_amd64.tar.gz", http.StatusOK},
				{"GET", "/gitlab/artifacts/v0.1.0/files/missing", http.StatusNotFound},
				{"GET", "/gitlab/releases/latest", http.StatusOK},
				{"GET", "/gitlab/index", http.StatusOK},
				{"GET", "/products", http.StatusOK},
				{"GET", "/products/search?q=gitlab", http.StatusOK},
				{"GET", "/artifacts/metadatas/gitlab", http.StatusOK},
				{"POST", "/releases/gitlab/v0.1.0", http.StatusOK},
			} {
				rec, _ := testutil.Do(t, h, testutil.Call{Method: c.method, Target: c.target})
				if rec.Code != c.want {
					t.Errorf("%s %s: status = %d, want %d; body = %s", c.method, c.target, rec.Code, c.want, rec.Body)
				}
			}

			rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/products"})
			var products []map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &products); err != nil || len(products) != 1 || products[0]["product"] != "gitlab" {
				t.Fatalf("GET /products = %s, %v", rec.Body, err)
			}

			// A published version stays immutable.
			if rec, _ := testutil.Do(t, h, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v0.1.0/files/x", Body: "x", Token: testutil.TestToken}); rec.Code != http.StatusConflict {
				t.Fatalf("PUT after publish: status = %d", rec.Code)
			}

			// Stale uploads are purged from the staging backend.
			testutil.PutAll(t, h, "v0.2.0", map[string]string{"registry.yaml": files["registry.yaml"]})
			regfs.PurgeStaleUploads(reg, time.Hour, time.Now().Add(2*time.Hour))
			staging2, _ := l.StagingKey("gitlab", "v0.2.0")
			if ok, _ := storage.DirExists(ctx, l.Staging(), staging2); ok {
				t.Fatal("stale staged version not purged")
			}
		})
	}
}

// TestOrphanVersion: files left under a version by a publication interrupted before release.json
// are not a version on an object store. They are not served, do not block a new upload, do not
// join the version published later, and the purge removes them once stale. On the disk, a
// directory without release.json stays a version (published before release.json existed).
func TestOrphanVersion(t *testing.T) {
	ctx := context.Background()
	orphan := "bin.local/assets/binaries/gitlab/v0.1.0/old.bin"
	files := testutil.Release()

	t.Run("object store", func(t *testing.T) {
		root, reg := testutil.NewRegistry(t)
		storeDir := t.TempDir()
		remote := objectStore{storage.NewDisk(storeDir)}
		reg.Layout = core.NewLayoutWith(root, remote, storage.NewDisk(root))
		endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{Token: testutil.TestToken})
		endpoints.AddReleaseRoutes(reg, "")
		h := reg.Mux
		if err := remote.Put(ctx, orphan, strings.NewReader("x"), 1, storage.PutOptions{}); err != nil {
			t.Fatal(err)
		}

		if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/gitlab/artifacts/v0.1.0/files/old.bin"}); rec.Code != http.StatusNotFound {
			t.Fatalf("GET an orphan file: status = %d, want 404", rec.Code)
		}
		if rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: "/releases/gitlab/v0.1.0"}); rec.Code != http.StatusNotFound {
			t.Fatalf("POST /releases on an orphan: status = %d, want 404", rec.Code)
		}

		// Stale orphans are purged; the staged version of a running upload is not an orphan.
		old := time.Now().Add(-3 * time.Hour)
		if err := os.Chtimes(filepath.Join(storeDir, filepath.FromSlash(orphan)), old, old); err != nil {
			t.Fatal(err)
		}
		fresh := "bin.local/assets/binaries/gitlab/v0.3.0/new.bin"
		if err := remote.Put(ctx, fresh, strings.NewReader("y"), 1, storage.PutOptions{}); err != nil {
			t.Fatal(err)
		}
		regfs.PurgeStaleUploads(reg, time.Hour, time.Now())
		if ok, _ := storage.Exists(ctx, remote, orphan); ok {
			t.Fatal("stale orphan not purged")
		}
		if ok, _ := storage.Exists(ctx, remote, fresh); !ok {
			t.Fatal("recent orphan purged before staging-ttl")
		}

		if err := remote.Put(ctx, orphan, strings.NewReader("x"), 1, storage.PutOptions{}); err != nil {
			t.Fatal(err)
		}
		testutil.PutAll(t, h, "v0.1.0", files)
		testutil.PublishOK(t, h, "/gitlab/artifacts/v0.1.0/publish")
		if ok, _ := storage.Exists(ctx, remote, orphan); ok {
			t.Fatal("the orphan joined the published version")
		}
		if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/gitlab/artifacts/v0.1.0/files/tool_0.1.0_linux_amd64.tar.gz"}); rec.Code != http.StatusOK {
			t.Fatalf("published file: status = %d", rec.Code)
		}
	})

	t.Run("disk", func(t *testing.T) {
		root, reg := testutil.NewRegistry(t)
		endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{Token: testutil.TestToken})
		h := reg.Mux
		if err := reg.Layout.Store().Put(ctx, orphan, strings.NewReader("x"), 1, storage.PutOptions{}); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-3 * time.Hour)
		_ = os.Chtimes(filepath.Join(root, filepath.FromSlash(orphan)), old, old)
		regfs.PurgeStaleUploads(reg, time.Hour, time.Now())
		if ok, _ := storage.Exists(ctx, reg.Layout.Store(), orphan); !ok {
			t.Fatal("the purge removed a version directory from the disk")
		}
		if rec, _ := testutil.Do(t, h, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v0.1.0/files/x", Body: "x", Token: testutil.TestToken}); rec.Code != http.StatusConflict {
			t.Fatalf("PUT into a version directory without release.json: status = %d, want 409", rec.Code)
		}
	})
}

// slowStore is an object store whose first write of an upload part blocks until release is
// closed, as a long transfer to a bucket would.
type slowStore struct {
	objectStore
	once     sync.Once
	started  chan struct{}
	release  chan struct{}
	partsKey string
}

func (s *slowStore) Put(ctx context.Context, key string, r io.Reader, size int64, opts storage.PutOptions) error {
	if strings.HasPrefix(key, s.partsKey+"/") {
		blocked := false
		s.once.Do(func() { blocked = true })
		if blocked {
			close(s.started)
			<-s.release
		}
	}
	return s.objectStore.Put(ctx, key, r, size, opts)
}

// TestUploadToObjectStoreOutsideLock: while an upload is being sent to a remote staging, other
// uploads go on; once copied into staging, the part is removed.
func TestUploadToObjectStoreOutsideLock(t *testing.T) {
	root, reg := testutil.NewRegistry(t)
	slow := &slowStore{
		objectStore: objectStore{storage.NewDisk(t.TempDir())},
		started:     make(chan struct{}),
		release:     make(chan struct{}),
		partsKey:    reg.Layout.UploadPartsKey(),
	}
	reg.Layout = core.NewLayoutWith(root, slow, slow)
	endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{Token: testutil.TestToken})
	h := reg.Mux

	done := make(chan int)
	go func() {
		rec, _ := testutil.Do(t, h, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v0.1.0/files/a.bin", Body: "slow", Token: testutil.TestToken})
		done <- rec.Code
	}()
	<-slow.started

	finished := make(chan int)
	go func() {
		rec, _ := testutil.Do(t, h, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v0.2.0/files/b.bin", Body: "fast", Token: testutil.TestToken})
		finished <- rec.Code
	}()
	select {
	case code := <-finished:
		if code != http.StatusCreated && code != http.StatusOK {
			t.Fatalf("second upload: status = %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("an upload waited for another one being sent to the bucket")
	}
	close(slow.release)
	if code := <-done; code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("first upload: status = %d", code)
	}

	ctx := context.Background()
	for version, body := range map[string]string{"v0.1.0": "slow", "v0.2.0": "fast"} {
		staging, _ := reg.Layout.StagingKey("gitlab", version)
		name := map[string]string{"v0.1.0": "a.bin", "v0.2.0": "b.bin"}[version]
		if got, err := slow.Get(ctx, staging+"/"+name); err != nil || string(got) != body {
			t.Fatalf("staged %s/%s = %q, %v", version, name, got, err)
		}
	}
	if parts, err := slow.List(ctx, reg.Layout.UploadPartsKey()); len(parts) > 0 || (err != nil && !errors.Is(err, storage.ErrNotExist)) {
		t.Fatalf("upload parts left: %v, %v", parts, err)
	}
}

// shaStore is an object store that keeps the SHA-256 given at write, as S3 keeps
// ChecksumSHA256, and counts the reads of each key.
type shaStore struct {
	objectStore
	mu    sync.Mutex
	sums  map[string]string
	opens map[string]int
}

func (s *shaStore) Put(ctx context.Context, key string, r io.Reader, size int64, opts storage.PutOptions) error {
	if err := s.objectStore.Put(ctx, key, r, size, opts); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sums[key] = opts.Sha256
	return nil
}

func (s *shaStore) Copy(ctx context.Context, src, dst string) error {
	if err := s.objectStore.Copy(ctx, src, dst); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sums[dst] = s.sums[src]
	return nil
}

func (s *shaStore) Stat(ctx context.Context, key string) (storage.Info, error) {
	info, err := s.objectStore.Stat(ctx, key)
	s.mu.Lock()
	defer s.mu.Unlock()
	info.Sha256 = s.sums[key]
	return info, err
}

func (s *shaStore) Open(ctx context.Context, key string) (storage.Object, error) {
	s.mu.Lock()
	s.opens[key]++
	s.mu.Unlock()
	return s.objectStore.Open(ctx, key)
}

// TestPublishReusesStoredSha256: with a staging that knows the SHA-256 of its objects, publishing
// checks the uploaded files without downloading them.
func TestPublishReusesStoredSha256(t *testing.T) {
	root, reg := testutil.NewRegistry(t)
	remote := &shaStore{objectStore: objectStore{storage.NewDisk(t.TempDir())}, sums: map[string]string{}, opens: map[string]int{}}
	reg.Layout = core.NewLayoutWith(root, remote, remote)
	endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{Token: testutil.TestToken})
	h := reg.Mux
	files := testutil.Release()
	testutil.PutAll(t, h, "v0.1.0", files)
	testutil.PublishOK(t, h, "/gitlab/artifacts/v0.1.0/publish")

	staging, _ := reg.Layout.StagingKey("gitlab", "v0.1.0")
	checked := 0
	for name := range files {
		if strings.HasSuffix(name, ".tar.gz") {
			checked++
			if n := remote.opens[staging+"/"+name]; n != 0 {
				t.Errorf("%s was read %d times to publish", name, n)
			}
		}
	}
	if checked == 0 {
		t.Fatal("the release has no archive to check")
	}

	// A wrong stored SHA-256 is caught as a corrupted upload would be.
	testutil.PutAll(t, h, "v0.2.0", files)
	staging2, _ := reg.Layout.StagingKey("gitlab", "v0.2.0")
	for name := range files {
		if strings.HasSuffix(name, ".tar.gz") {
			remote.sums[staging2+"/"+name] = testutil.Sha("something else")
		}
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: "/gitlab/artifacts/v0.2.0/publish", Token: testutil.TestToken}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("publish with a wrong stored sha256: status = %d", rec.Code)
	}
}
