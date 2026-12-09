package core

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/storage"
)

func TestServeFileOutlivesWriteDeadline(t *testing.T) {
	defer func(d time.Duration) { downloadIdleTimeout = d }(downloadIdleTimeout)
	downloadIdleTimeout = time.Second

	root := t.TempDir()
	data := bytes.Repeat([]byte("0123456789abcdef"), 1<<20) // 16 MiB, more than the socket buffers
	if err := os.WriteFile(filepath.Join(root, "big.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	backend := storage.NewDisk(root)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The fixed deadline the server sets on every response.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
		ServeFile(w, r, backend, "big.bin", 0)
	}))
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got bytes.Buffer
	buf := make([]byte, 256<<10)
	start := time.Now()
	for {
		n, err := resp.Body.Read(buf)
		got.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("after %d bytes: %v", got.Len(), err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if time.Since(start) < 300*time.Millisecond {
		t.Fatalf("download took %v: too fast to cross the deadline", time.Since(start))
	}
	if !bytes.Equal(got.Bytes(), data) {
		t.Fatalf("got %d bytes, want %d", got.Len(), len(data))
	}
}

func TestServeFileRanges(t *testing.T) {
	root := t.TempDir()
	data := []byte("0123456789abcdefghij") // 20 bytes
	if err := os.WriteFile(filepath.Join(root, "f.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	backend := storage.NewDisk(root)
	serve := func(method string, header map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/f.bin", nil)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		ServeFile(rec, req, backend, "f.bin", 0)
		return rec
	}

	full := serve(http.MethodGet, map[string]string{"Accept-Encoding": "gzip"})
	if full.Code != http.StatusOK || full.Header().Get("Accept-Ranges") != "bytes" || full.Body.String() != string(data) {
		t.Fatalf("GET: %d %v", full.Code, full.Header())
	}
	if full.Header().Get("Content-Encoding") != "" {
		t.Fatalf("the response is compressed: %q", full.Header().Get("Content-Encoding"))
	}
	part := serve(http.MethodGet, map[string]string{"Range": "bytes=5-9"})
	if part.Code != http.StatusPartialContent || part.Header().Get("Content-Range") != "bytes 5-9/20" ||
		part.Header().Get("Content-Length") != "5" || part.Body.String() != "56789" {
		t.Fatalf("Range: %d %v %q", part.Code, part.Header(), part.Body)
	}
	head := serve(http.MethodHead, nil)
	if head.Code != http.StatusOK || head.Header().Get("Content-Length") != "20" || head.Header().Get("Accept-Ranges") != "bytes" || head.Body.Len() != 0 {
		t.Fatalf("HEAD: %d %v", head.Code, head.Header())
	}
	if outside := serve(http.MethodGet, map[string]string{"Range": "bytes=50-60"}); outside.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("Range outside the file: %d", outside.Code)
	}
}

func TestServeFileRangeOutlivesWriteDeadline(t *testing.T) {
	defer func(d time.Duration) { downloadIdleTimeout = d }(downloadIdleTimeout)
	downloadIdleTimeout = time.Second

	root := t.TempDir()
	data := bytes.Repeat([]byte("0123456789abcdef"), 2<<20) // 32 MiB
	if err := os.WriteFile(filepath.Join(root, "big.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	backend := storage.NewDisk(root)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
		ServeFile(w, r, backend, "big.bin", 0)
	}))
	defer srv.Close()

	// The second half of the file, read slowly: longer than the fixed deadline.
	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	req.Header.Set("Range", "bytes=16777216-")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got bytes.Buffer
	buf := make([]byte, 256<<10)
	start := time.Now()
	for {
		n, err := resp.Body.Read(buf)
		got.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("after %d bytes: %v", got.Len(), err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if resp.StatusCode != http.StatusPartialContent || time.Since(start) < 300*time.Millisecond {
		t.Fatalf("status %d after %v", resp.StatusCode, time.Since(start))
	}
	if !bytes.Equal(got.Bytes(), data[16<<20:]) {
		t.Fatalf("got %d bytes, want %d", got.Len(), len(data)-16<<20)
	}
}
