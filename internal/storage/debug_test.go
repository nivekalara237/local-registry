package storage

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// debugLog sends slog to a buffer at the debug level for the test.
func debugLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// sizedCopier counts the calls to CopySized.
type sizedCopier struct {
	noRename
	sized atomic.Int32
}

func (s *sizedCopier) CopySized(ctx context.Context, src, dst string, _ Info) error {
	s.sized.Add(1)
	return s.Copy(ctx, src, dst)
}

func TestDebugKeepsRenameAndLogs(t *testing.T) {
	buf := debugLog(t)
	d, root := newDisk(t, staged)
	b := Debug(d, "disk")
	if _, ok := b.(Renamer); !ok {
		t.Fatal("Rename lost")
	}
	if Name(b) != "disk" || Name(d) != "storage" {
		t.Fatalf("names = %q, %q", Name(b), Name(d))
	}
	if err := Promote(context.Background(), b, stagingPrefix, b, finalPrefix, stagedFiles, nil, "release.json"); err != nil {
		t.Fatal(err)
	}
	checkPromoted(t, b, b)
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(finalPrefix))); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "level=DEBUG msg=storage backend=disk op=Rename src=bin.local/.uploads/p/v dst=bin.local/assets/binaries/p/v") {
		t.Fatalf("no Rename line:\n%s", out)
	}
	// A missing key is said as such, not as an error.
	if _, err := b.Stat(context.Background(), "nope"); err == nil {
		t.Fatal("Stat of a missing key")
	}
	if !strings.Contains(buf.String(), "op=Stat key=nope size=0") || !strings.Contains(buf.String(), "missing=true") {
		t.Fatalf("missing Stat:\n%s", buf)
	}
}

func TestDebugCopiesAndStreams(t *testing.T) {
	buf := debugLog(t)
	d, _ := newDisk(t, staged)
	inner := &sizedCopier{noRename: noRename{d}}
	b := Debug(inner, "s3")
	if _, ok := b.(Renamer); ok {
		t.Fatal("Rename made up")
	}
	known := map[string]Info{"a.bin": {Size: 3}, "registry.yaml": {Size: 7}}
	if err := Promote(context.Background(), b, stagingPrefix, b, finalPrefix, stagedFiles, known, "release.json"); err != nil {
		t.Fatal(err)
	}
	checkPromoted(t, b, b)
	if n := inner.sized.Load(); n != 2 {
		t.Fatalf("CopySized calls = %d, want 2", n)
	}
	out := buf.String()
	for _, want := range []string{
		`msg="promote started" mode=copy from=s3 to=s3 files=3`,
		`msg="storage copy started" backend=s3 src=bin.local/.uploads/p/v/a.bin`,
		"op=CopySized src=bin.local/.uploads/p/v/a.bin dst=bin.local/assets/binaries/p/v/a.bin size=3",
		"op=PutIfAbsent key=bin.local/assets/binaries/p/v/release.json",
		"op=DeletePrefix prefix=bin.local/.uploads/p/v",
		`msg="promote done" mode=copy`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}

	// Across backends, each file is streamed with its progress.
	buf.Reset()
	staging, _ := newDisk(t, staged)
	store, _ := newDisk(t, nil)
	if err := Promote(context.Background(), Debug(staging, "disk"), stagingPrefix, Debug(noRename{store}, "s3"), finalPrefix, stagedFiles, nil, "release.json"); err != nil {
		t.Fatal(err)
	}
	if out := buf.String(); !strings.Contains(out, `msg="[disk:==============================:s3] 100%  3B in`) ||
		!strings.Contains(out, "op=promote file=bin.local/assets/binaries/p/v/a.bin") {
		t.Fatalf("no progress:\n%s", out)
	}
}

func TestDebugFallsBackToCopy(t *testing.T) {
	debugLog(t)
	d, _ := newDisk(t, staged)
	b := Debug(noRename{d}, "disk").(SizedCopier)
	if err := b.CopySized(context.Background(), stagingPrefix+"/a.bin", "x/a.bin", Info{Size: 3}); err != nil {
		t.Fatal(err)
	}
	if got := get(t, d, "x/a.bin"); got != "aaa" {
		t.Fatalf("copy = %q", got)
	}
}

func TestDebugErrorsPassThrough(t *testing.T) {
	buf := debugLog(t)
	d, _ := newDisk(t, nil)
	b := Debug(d, "disk")
	err := b.DeletePrefix(context.Background(), "")
	if err == nil {
		t.Fatal("empty prefix accepted")
	}
	if want := d.DeletePrefix(context.Background(), ""); want.Error() != err.Error() {
		t.Fatalf("error = %v, want %v", err, want)
	}
	if !strings.Contains(buf.String(), "op=DeletePrefix prefix=\"\"") || !strings.Contains(buf.String(), "error=") {
		t.Fatalf("no error line:\n%s", buf)
	}
}

func TestDebugWalkPutFileAndSign(t *testing.T) {
	buf := debugLog(t)
	ctx := context.Background()
	d, root := newDisk(t, staged)
	b := Debug(d, "disk")

	n := 0
	if err := b.Walk(ctx, stagingPrefix, func(string, Entry) error { n++; return nil }); err != nil || n != 3 {
		t.Fatalf("Walk = %d, %v", n, err)
	}
	if !strings.Contains(buf.String(), "op=Walk prefix=bin.local/.uploads/p/v objects=3") {
		t.Fatalf("no Walk line:\n%s", buf)
	}
	local := filepath.Join(root, "local")
	if err := os.WriteFile(local, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := b.PutFile(ctx, "x/local", local, PutOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "op=PutFile key=x/local") {
		t.Fatalf("no PutFile line:\n%s", buf)
	}

	// The disk cannot sign.
	if _, err := b.(Signer).SignedURL(ctx, "k", "k", time.Minute); err == nil {
		t.Fatal("the disk signed a URL")
	}
	// S3 signs; the URL is never written.
	s3b := Debug(offlineS3(S3Config{Bucket: "bucket"}), "s3").(Signer)
	u, err := s3b.SignedURL(ctx, "k", "k", time.Minute)
	if err != nil || !strings.Contains(u, "X-Amz-Signature=") {
		t.Fatalf("SignedURL = %q, %v", u, err)
	}
	if _, err := s3b.SignedURL(ctx, "k", "k", time.Second); err == nil {
		t.Fatal("a ttl of a second accepted")
	}
	if !strings.Contains(buf.String(), "op=SignedURL key=k ttl=1m0s") || strings.Contains(buf.String(), "X-Amz-Signature") {
		t.Fatalf("SignedURL lines:\n%s", buf)
	}
}
