package endpoints_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
				{"GET", "/releases/search?publishedBy=1ec1c26b50d5", http.StatusOK},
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
			regfs.PurgeStaleUploads(reg, time.Hour, time.Hour, time.Now().Add(2*time.Hour))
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
		regfs.PurgeStaleUploads(reg, time.Hour, time.Hour, time.Now())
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
		regfs.PurgeStaleUploads(reg, time.Hour, time.Hour, time.Now())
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
	files["metadata.json"] = `{"project_name":"tool","tag":"v0.2.0","version":"0.2.0"}`
	testutil.PutAll(t, h, "v0.2.0", files)
	staging2, _ := reg.Layout.StagingKey("gitlab", "v0.2.0")
	for name := range files {
		if strings.HasSuffix(name, ".tar.gz") {
			remote.sums[staging2+"/"+name] = testutil.Sha("something else")
		}
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: "/gitlab/artifacts/v0.2.0/publish", Token: testutil.TestToken}); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "sha256") {
		t.Fatalf("publish with a wrong stored sha256: status = %d, body = %s", rec.Code, rec.Body)
	}
}

// countingStore is an object store that counts its reads.
type countingStore struct {
	objectStore
	mu    sync.Mutex
	gets  map[string]int
	lists map[string]int
	walks map[string]int
	stats map[string]int
}

func newCountingStore(dir string) *countingStore {
	return &countingStore{objectStore: objectStore{storage.NewDisk(dir)}, gets: map[string]int{}, lists: map[string]int{}, walks: map[string]int{}, stats: map[string]int{}}
}

func (s *countingStore) Get(ctx context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	s.gets[key]++
	s.mu.Unlock()
	return s.objectStore.Get(ctx, key)
}

func (s *countingStore) List(ctx context.Context, prefix string) ([]storage.Entry, error) {
	s.mu.Lock()
	s.lists[prefix]++
	s.mu.Unlock()
	return s.objectStore.List(ctx, prefix)
}

func (s *countingStore) Walk(ctx context.Context, prefix string, fn func(string, storage.Entry) error) error {
	s.mu.Lock()
	s.walks[prefix]++
	s.mu.Unlock()
	return s.objectStore.Walk(ctx, prefix, fn)
}

func (s *countingStore) Stat(ctx context.Context, key string) (storage.Info, error) {
	s.mu.Lock()
	s.stats[key]++
	s.mu.Unlock()
	return s.objectStore.Stat(ctx, key)
}

func (s *countingStore) reads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, m := range []map[string]int{s.gets, s.lists, s.walks} {
		for _, c := range m {
			n += c
		}
	}
	return n
}

// TestReadsOfObjectStoreAreCached: on an object store, the read routes answer from memory once
// loaded, trust index.json without listing the versions, and see a new publication at once.
func TestReadsOfObjectStoreAreCached(t *testing.T) {
	root, reg := testutil.NewRegistry(t)
	remote := newCountingStore(t.TempDir())
	reg.Layout = core.NewLayoutWith(root, remote, remote)
	l := reg.Layout
	endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{Token: testutil.TestToken})
	endpoints.AddProductRoutes(reg)
	h := reg.Mux
	files := testutil.Release()
	testutil.PutAll(t, h, "v0.1.0", files)
	testutil.PublishOK(t, h, "/gitlab/artifacts/v0.1.0/publish?latest=true")

	reads := []string{"/products", "/gitlab/index", "/products/search?q=gitlab", "/releases/search?publishedBy=1ec1c26b50d5"}
	get := func() {
		t.Helper()
		for _, target := range reads {
			if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: target}); rec.Code != http.StatusOK {
				t.Fatalf("GET %s: status = %d", target, rec.Code)
			}
		}
	}
	productDir, _ := l.ProductKey("gitlab")
	listed := remote.lists[productDir] // by the publication, which rebuilds index.json
	get()
	if n := remote.lists[productDir] - listed; n != 0 {
		t.Fatalf("the versions were listed %d times to check index.json", n)
	}
	before := remote.reads()
	get()
	if after := remote.reads(); after != before {
		t.Fatalf("cached reads hit the store %d times", after-before)
	}

	// A publication shows at once.
	files["metadata.json"] = `{"project_name":"tool","tag":"v0.2.0","version":"0.2.0"}`
	testutil.PutAll(t, h, "v0.2.0", files)
	testutil.PublishOK(t, h, "/gitlab/artifacts/v0.2.0/publish")
	_, idx := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/gitlab/index"})
	if versions, _ := idx["versions"].([]any); len(versions) != 2 {
		t.Fatalf("index after a second publication = %v", idx)
	}

	// index.json is trusted, and changes made by hand show once the cache expires.
	ctx := context.Background()
	raw, err := remote.Get(ctx, productDir+"/index.json")
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), `"displayName": "`, `"displayName": "Edited `, 1)
	if err := remote.Put(ctx, productDir+"/index.json", strings.NewReader(edited), int64(len(edited)), storage.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, idx := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/gitlab/index"}); strings.HasPrefix(fmt.Sprint(idx["displayName"]), "Edited") {
		t.Fatal("a cached index was read again")
	}
	l.Cache().Invalidate() // as the ttl would
	if _, idx := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/gitlab/index"}); !strings.HasPrefix(fmt.Sprint(idx["displayName"]), "Edited") {
		t.Fatalf("index.json not trusted on an object store: %v", idx["displayName"])
	}
}

// TestQuotasOfObjectStoreAreTracked: on an object store, the quotas list the staging once, then
// follow the uploads in memory; publishing makes them list it again.
func TestQuotasOfObjectStoreAreTracked(t *testing.T) {
	root, reg := testutil.NewRegistry(t)
	remote := newCountingStore(t.TempDir())
	reg.Layout = core.NewLayoutWith(root, remote, remote)
	l := reg.Layout
	endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{Token: testutil.TestToken, MaxVersionFiles: 2})
	h := reg.Mux
	put := func(version, name, body string) int {
		t.Helper()
		rec, _ := testutil.Do(t, h, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/" + version + "/files/" + name, Body: body, Token: testutil.TestToken})
		return rec.Code
	}
	if c := put("v0.1.0", "a.bin", "a"); c >= 300 {
		t.Fatalf("PUT a: %d", c)
	}
	if c := put("v0.1.0", "b.bin", "b"); c >= 300 {
		t.Fatalf("PUT b: %d", c)
	}
	if c := put("v0.1.0", "c.bin", "c"); c != http.StatusUnprocessableEntity {
		t.Fatalf("PUT of a third file: status = %d, want 422", c)
	}
	if c := put("v0.1.0", "a.bin", "replaced"); c >= 300 {
		t.Fatalf("PUT replacing a: %d", c)
	}
	if n := remote.walks[l.UploadsKey()]; n != 1 {
		t.Fatalf("the staging was walked %d times, want 1", n)
	}

	// A purge (as a publication) changes the staging: the next upload lists it again.
	regfs.PurgeStaleUploads(reg, time.Hour, time.Hour, time.Now().Add(2*time.Hour))
	if c := put("v0.1.0", "c.bin", "c"); c >= 300 {
		t.Fatalf("PUT after the purge emptied the version: %d", c)
	}
	if n := remote.walks[l.UploadsKey()]; n != 2 {
		t.Fatalf("the staging was walked %d times after a purge, want 2", n)
	}
}

// TestDownloads: a file is served from one Open (no Stat), the published check of an object
// store comes from the cached index, and the ETag makes conditional and range requests work.
func TestDownloads(t *testing.T) {
	for name, remote := range map[string]bool{"disk": false, "object store": true} {
		t.Run(name, func(t *testing.T) {
			root, reg := testutil.NewRegistry(t)
			var counter *countingStore
			if remote {
				counter = newCountingStore(t.TempDir())
				reg.Layout = core.NewLayoutWith(root, counter, counter)
			}
			endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{Token: testutil.TestToken})
			endpoints.AddReleaseRoutes(reg, "")
			h := reg.Mux
			files := testutil.Release()
			testutil.PutAll(t, h, "v0.1.0", files)
			testutil.PublishOK(t, h, "/gitlab/artifacts/v0.1.0/publish")
			const target = "/gitlab/artifacts/v0.1.0/files/tool_0.1.0_linux_amd64.tar.gz"

			rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: target}) // loads the index
			etag := rec.Header().Get("ETag")
			if rec.Code != http.StatusOK || rec.Body.String() != files["tool_0.1.0_linux_amd64.tar.gz"] || etag == "" {
				t.Fatalf("GET: %d, %q, ETag %q", rec.Code, rec.Body, etag)
			}
			if remote {
				before := 0
				for _, n := range counter.stats {
					before += n
				}
				testutil.Do(t, h, testutil.Call{Method: "GET", Target: target})
				after := 0
				for _, n := range counter.stats {
					after += n
				}
				if after != before {
					t.Fatalf("a download made %d Stat calls", after-before)
				}
			}
			if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: target, Header: map[string]string{"If-None-Match": etag}}); rec.Code != http.StatusNotModified {
				t.Fatalf("If-None-Match: status = %d", rec.Code)
			}
			rec, _ = testutil.Do(t, h, testutil.Call{Method: "GET", Target: target, Header: map[string]string{"Range": "bytes=1-3", "If-Range": etag}})
			if rec.Code != http.StatusPartialContent || rec.Body.String() != "INU" {
				t.Fatalf("Range with If-Range: %d %q", rec.Code, rec.Body)
			}
			if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/gitlab/artifacts/v0.9.9/files/x"}); rec.Code != http.StatusNotFound {
				t.Fatalf("unpublished version: status = %d", rec.Code)
			}
			if remote {
				// A published version the index lacks (index.json not rewritten) is still served.
				ctx := context.Background()
				productDir, _ := reg.Layout.ProductKey("gitlab")
				raw, err := counter.Get(ctx, productDir+"/index.json")
				if err != nil {
					t.Fatal(err)
				}
				other := strings.ReplaceAll(string(raw), `"v0.1.0"`, `"v0.0.1"`)
				if err := counter.Put(ctx, productDir+"/index.json", strings.NewReader(other), int64(len(other)), storage.PutOptions{}); err != nil {
					t.Fatal(err)
				}
				reg.Layout.Cache().Invalidate()
				if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: target}); rec.Code != http.StatusOK {
					t.Fatalf("published version missing from the index: status = %d", rec.Code)
				}
			}
		})
	}
}

// signingStore is an objectStore that signs URLs.
type signingStore struct{ objectStore }

func (signingStore) Caps() storage.Capabilities { return storage.Capabilities{SignedURL: true} }

func (signingStore) SignedURL(_ context.Context, key, _ string, ttl time.Duration) (string, error) {
	return "https://bucket.example/" + key + "?X-Amz-Expires=" + fmt.Sprint(int(ttl.Seconds())), nil
}

func TestReleaseFilesRedirect(t *testing.T) {
	root, reg := testutil.NewRegistry(t)
	store := signingStore{objectStore{storage.NewDisk(t.TempDir())}}
	reg.Layout = core.NewLayoutWith(root, store, store).WithSignedDownloads(5 * time.Minute)
	endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{Token: testutil.TestToken})
	endpoints.AddReleaseRoutes(reg, "")
	h := reg.Mux
	files := testutil.Release()
	testutil.PutAll(t, h, "v0.1.0", files)
	const target = "/gitlab/artifacts/v0.1.0/files/tool_0.1.0_linux_amd64.tar.gz"

	// Staged, not published: nothing is signed.
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: target}); rec.Code != http.StatusNotFound {
		t.Fatalf("unpublished: %d", rec.Code)
	}
	testutil.PublishOK(t, h, "/gitlab/artifacts/v0.1.0/publish")
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: target})
	want := "https://bucket.example/bin.local/assets/binaries/gitlab/v0.1.0/tool_0.1.0_linux_amd64.tar.gz?X-Amz-Expires=300"
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != want {
		t.Fatalf("published: %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/gitlab/artifacts/v0.1.0/files/missing"}); rec.Code != http.StatusNotFound {
		t.Fatalf("missing file: %d", rec.Code)
	}
}

// breakingStore is an objectStore whose Put of the upload parts, Open or reads can be made to fail.
type breakingStore struct {
	objectStore
	putParts, open, read *bool
}

var errBroken = errors.New("broken store")

func (s breakingStore) Put(ctx context.Context, key string, r io.Reader, size int64, opts storage.PutOptions) error {
	if *s.putParts && strings.Contains(key, ".uploads-parts") {
		return errBroken
	}
	// No SHA-256 kept: publishing must read and hash the files.
	return s.objectStore.Put(ctx, key, r, size, storage.PutOptions{})
}

func (s breakingStore) Open(ctx context.Context, key string) (storage.Object, error) {
	if *s.open {
		return nil, errBroken
	}
	o, err := s.objectStore.Open(ctx, key)
	if err != nil || !*s.read {
		return o, err
	}
	return brokenReads{o}, nil
}

// brokenReads is an object whose reads fail.
type brokenReads struct{ storage.Object }

func (brokenReads) Read([]byte) (int, error) { return 0, errBroken }

func TestUploadAndPublishOnABreakingStore(t *testing.T) {
	var putParts, open, read bool
	root, reg := testutil.NewRegistry(t)
	store := breakingStore{objectStore{storage.NewDisk(t.TempDir())}, &putParts, &open, &read}
	reg.Layout = core.NewLayoutWith(root, store, store)
	endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{Token: testutil.TestToken})
	h := reg.Mux
	files := testutil.Release()

	// Sending the upload to the bucket fails: the upload fails.
	putParts = true
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v0.1.0/files/registry.yaml",
		Body: files["registry.yaml"], Token: testutil.TestToken})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("upload with the bucket failing: %d", rec.Code)
	}
	putParts = false
	testutil.PutAll(t, h, "v0.1.0", files)

	// Publishing hashes the files: an object that cannot be opened, or read, fails it.
	for name, broken := range map[string]*bool{"open": &open, "read": &read} {
		*broken = true
		rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: "/gitlab/artifacts/v0.1.0/publish", Token: testutil.TestToken})
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("publish with %s failing: %d", name, rec.Code)
		}
		*broken = false
	}
	testutil.PublishOK(t, h, "/gitlab/artifacts/v0.1.0/publish")
}
