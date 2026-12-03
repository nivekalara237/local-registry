package core_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/core"
	"github.com/nivekalara237/local-registry/internal/storage"
	"github.com/nivekalara237/local-registry/internal/testutil"
)

// signingStore is a disk backend that signs URLs, as an object store does.
type signingStore struct {
	storage.AbstractBackend
	err error
	ttl time.Duration
}

func (s *signingStore) Caps() storage.Capabilities { return storage.Capabilities{SignedURL: true} }

func (s *signingStore) SignedURL(_ context.Context, key, filename string, ttl time.Duration) (string, error) {
	s.ttl = ttl
	if s.err != nil {
		return "", s.err
	}
	return "https://bucket.example/" + key + "?name=" + filename + "&X-Amz-Signature=SECRET", nil
}

const toolTarget = "/assets/binary/bin.local%2Fassets%2Fbinaries%2Fgitlab%2Fv1%2Ftool.bin"

func redirectRegistry(t *testing.T, ttl time.Duration) (*core.Registry, *signingStore) {
	t.Helper()
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "bin.local/assets/binaries/gitlab/v1/tool.bin"), "BINARY")
	store := &signingStore{AbstractBackend: storage.NewDisk(root)}
	s := core.NewRegistry(root)
	s.Layout = core.NewLayoutWith(root, store, store).WithSignedDownloads(ttl)
	s.AddFileRoute("/assets/binary/{filePath}", "GET", "filePath")
	return s, store
}

func TestSignedDownloadRedirects(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	s, store := redirectRegistry(t, 10*time.Minute)
	if s.Layout.SignedDownloadTTL() != 10*time.Minute {
		t.Fatalf("ttl = %s", s.Layout.SignedDownloadTTL())
	}
	rec := serve(t, s.Mux, http.MethodGet, toolTarget)
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusFound || loc != "https://bucket.example/bin.local/assets/binaries/gitlab/v1/tool.bin?name=tool.bin&X-Amz-Signature=SECRET" {
		t.Fatalf("GET: %d, Location %q", rec.Code, loc)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Disposition") != "" || store.ttl != 10*time.Minute {
		t.Fatalf("GET headers = %v, ttl %s", rec.Header(), store.ttl)
	}
	if !strings.Contains(logs.String(), `msg="download redirected" key=bin.local/assets/binaries/gitlab/v1/tool.bin size=6 ttl=10m0s`) {
		t.Fatalf("no debug line:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), "SECRET") {
		t.Fatal("the signed URL is in the logs")
	}

	// HEAD is answered here: a URL signed for GET does not take a HEAD.
	rec = serve(t, s.Mux, http.MethodHead, toolTarget)
	if rec.Code != http.StatusOK || rec.Header().Get("Location") != "" || rec.Header().Get("Content-Length") != "6" ||
		rec.Header().Get("ETag") == "" || !strings.Contains(rec.Header().Get("Content-Disposition"), "tool.bin") {
		t.Fatalf("HEAD: %d, %v", rec.Code, rec.Header())
	}
	etag, modified := rec.Header().Get("ETag"), rec.Header().Get("Last-Modified")

	// A conditional GET the file matches answers 304 here: nothing leaves the store.
	for _, h := range []map[string]string{
		{"If-None-Match": etag},
		{"If-None-Match": `"other", ` + etag},
		{"If-Modified-Since": modified},
	} {
		rec, _ := testutil.Do(t, s.Mux, testutil.Call{Method: "GET", Target: toolTarget, Header: h})
		if rec.Code != http.StatusNotModified || rec.Header().Get("Location") != "" {
			t.Fatalf("%v: %d, %v", h, rec.Code, rec.Header())
		}
	}
	if rec, _ := testutil.Do(t, s.Mux, testutil.Call{Method: "GET", Target: toolTarget, Header: map[string]string{"If-None-Match": `"other"`}}); rec.Code != http.StatusFound {
		t.Fatalf("If-None-Match of another file: %d", rec.Code)
	}
	// Range follows the redirect to the store.
	if rec, _ := testutil.Do(t, s.Mux, testutil.Call{Method: "GET", Target: toolTarget, Header: map[string]string{"Range": "bytes=1-3"}}); rec.Code != http.StatusFound {
		t.Fatalf("Range: %d", rec.Code)
	}

	// A missing file answers 404 here, not an error page of the store.
	if rec := serve(t, s.Mux, http.MethodGet, "/assets/binary/bin.local%2Fassets%2Fbinaries%2Fgitlab%2Fv1%2Fnope"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing: %d", rec.Code)
	}
	// A signing failure is an error, not a silent stream.
	store.err = errors.New("no credentials")
	if rec := serve(t, s.Mux, http.MethodGet, toolTarget); rec.Code != http.StatusInternalServerError || rec.Header().Get("Location") != "" {
		t.Fatalf("signing failure: %d", rec.Code)
	}
}

func TestSignedDownloadsNeedASigner(t *testing.T) {
	// Without WithSignedDownloads, the file is streamed.
	s, _ := redirectRegistry(t, 0)
	if rec := serve(t, s.Mux, http.MethodGet, toolTarget); rec.Code != http.StatusOK || rec.Body.String() != "BINARY" {
		t.Fatalf("proxy: %d %q", rec.Code, rec.Body)
	}
	// The disk cannot sign: WithSignedDownloads has no effect.
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "bin.local/assets/binaries/gitlab/v1/tool.bin"), "BINARY")
	disk := core.NewRegistry(root)
	disk.Layout = core.NewLayout(root).WithSignedDownloads(time.Minute)
	disk.AddFileRoute("/assets/binary/{filePath}", "GET", "filePath")
	if disk.Layout.SignedDownloadTTL() != 0 {
		t.Fatal("the disk signs")
	}
	rec := httptest.NewRecorder()
	disk.Mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, toolTarget, nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "BINARY" {
		t.Fatalf("disk: %d %q", rec.Code, rec.Body)
	}
}

// plainStore hides the Info of its objects and can fail Stat: ServeFile must Stat them.
type plainStore struct {
	storage.AbstractBackend
	statErr error
}

func (p *plainStore) Open(ctx context.Context, key string) (storage.Object, error) {
	o, err := p.AbstractBackend.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	return struct{ storage.Object }{o}, nil
}

func (p *plainStore) Stat(ctx context.Context, key string) (storage.Info, error) {
	if p.statErr != nil {
		return storage.Info{}, p.statErr
	}
	return p.AbstractBackend.Stat(ctx, key)
}

func TestServeFileStats(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "bin.local/assets/binaries/gitlab/v1/tool.bin"), "BINARY")
	store := &plainStore{AbstractBackend: storage.NewDisk(root)}
	s := core.NewRegistry(root)
	s.Layout = core.NewLayoutWith(root, store, store)
	s.AddFileRoute("/assets/binary/{filePath}", "GET", "filePath")
	if rec := serve(t, s.Mux, http.MethodGet, toolTarget); rec.Code != http.StatusOK || rec.Body.String() != "BINARY" || rec.Header().Get("ETag") == "" {
		t.Fatalf("object without Info: %d %q", rec.Code, rec.Body)
	}
	store.statErr = errors.New("stat failed")
	if rec := serve(t, s.Mux, http.MethodGet, toolTarget); rec.Code != http.StatusNotFound {
		t.Fatalf("Stat failing: %d", rec.Code)
	}

	// In redirect mode, a Stat that fails otherwise than "missing" is an error, not a 404.
	r, _ := redirectRegistry(t, time.Minute)
	failing := &plainStore{AbstractBackend: r.Layout.Store(), statErr: errors.New("store down")}
	signing := &signingStore{AbstractBackend: failing}
	r.Layout = core.NewLayoutWith(root, signing, signing).WithSignedDownloads(time.Minute)
	if rec := serve(t, r.Mux, http.MethodGet, toolTarget); rec.Code != http.StatusInternalServerError || rec.Header().Get("Location") != "" {
		t.Fatalf("redirect with Stat failing: %d", rec.Code)
	}
}
