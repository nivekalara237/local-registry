package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// fakeErr is the error a fakeS3 answers an operation with.
type fakeErr struct {
	status int
	code   string
}

// fakeS3 answers the S3 operations of the backend with canned results, or with the error set
// for an operation in errs: enough to reach the error paths a real store does not take on demand.
type fakeS3 struct {
	mu        sync.Mutex
	errs      map[string]fakeErr
	calls     []string
	body      string            // content of every object
	meta      map[string]string // user metadata of every object
	keys      []string          // full keys listed under any prefix
	delErrors bool              // DeleteObjects reports a failed key
}

// op names the S3 operation of r.
func (f *fakeS3) op(r *http.Request) string {
	q := r.URL.Query()
	object := strings.Count(strings.Trim(r.URL.Path, "/"), "/") > 0
	switch r.Method {
	case http.MethodHead:
		if object {
			return "HeadObject"
		}
		return "HeadBucket"
	case http.MethodGet:
		if q.Has("list-type") {
			return "ListObjectsV2"
		}
		return "GetObject"
	case http.MethodPut:
		switch {
		case q.Has("partNumber") && r.Header.Get("X-Amz-Copy-Source") != "":
			return "UploadPartCopy"
		case q.Has("partNumber"):
			return "UploadPart"
		case r.Header.Get("X-Amz-Copy-Source") != "":
			return "CopyObject"
		}
		return "PutObject"
	case http.MethodPost:
		switch {
		case q.Has("uploads"):
			return "CreateMultipartUpload"
		case q.Has("uploadId"):
			return "CompleteMultipartUpload"
		case q.Has("delete"):
			return "DeleteObjects"
		}
	case http.MethodDelete:
		if q.Has("uploadId") {
			return "AbortMultipartUpload"
		}
		return "DeleteObject"
	}
	return "unknown"
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	op := f.op(r)
	f.mu.Lock()
	f.calls = append(f.calls, op)
	e, failing := f.errs[op]
	f.mu.Unlock()
	if failing {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(e.status)
		if r.Method != http.MethodHead {
			fmt.Fprintf(w, "<Error><Code>%s</Code><Message>fake %s</Message></Error>", e.code, op)
		}
		return
	}
	const etag = `"etag"`
	switch op {
	case "HeadBucket", "PutObject", "UploadPart":
		w.Header().Set("ETag", etag)
	case "HeadObject":
		for k, v := range f.meta {
			w.Header().Set("X-Amz-Meta-"+k, v)
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(f.body)))
		w.Header().Set("Last-Modified", "Thu, 03 Dec 2026 10:00:00 GMT")
		w.Header().Set("ETag", etag)
	case "GetObject":
		body := f.body
		if rng := r.Header.Get("Range"); rng != "" {
			from, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rng, "bytes="), "-"))
			body = body[from:]
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(f.body)-1, len(f.body)))
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.WriteHeader(http.StatusPartialContent)
		}
		_, _ = io.WriteString(w, body)
	case "ListObjectsV2":
		var b strings.Builder
		b.WriteString("<ListBucketResult><Name>bucket</Name><IsTruncated>false</IsTruncated>")
		for _, k := range f.keys {
			fmt.Fprintf(&b, "<Contents><Key>%s</Key><Size>3</Size><LastModified>2026-12-03T10:00:00.000Z</LastModified></Contents>", k)
		}
		b.WriteString("</ListBucketResult>")
		_, _ = io.WriteString(w, b.String())
	case "CreateMultipartUpload":
		_, _ = io.WriteString(w, "<InitiateMultipartUploadResult><Bucket>bucket</Bucket><Key>k</Key><UploadId>up-1</UploadId></InitiateMultipartUploadResult>")
	case "UploadPartCopy":
		_, _ = io.WriteString(w, "<CopyPartResult><ETag>"+etag+"</ETag></CopyPartResult>")
	case "CopyObject":
		_, _ = io.WriteString(w, "<CopyObjectResult><ETag>"+etag+"</ETag></CopyObjectResult>")
	case "CompleteMultipartUpload":
		_, _ = io.WriteString(w, "<CompleteMultipartUploadResult><ETag>"+etag+"</ETag></CompleteMultipartUploadResult>")
	case "DeleteObjects":
		if f.delErrors {
			_, _ = io.WriteString(w, "<DeleteResult><Error><Key>p/a</Key><Code>AccessDenied</Code><Message>no</Message></Error></DeleteResult>")
			return
		}
		_, _ = io.WriteString(w, "<DeleteResult></DeleteResult>")
	case "AbortMultipartUpload", "DeleteObject":
		w.WriteHeader(http.StatusNoContent)
	}
}

// fail makes the next calls of op answer status with code.
func (f *fakeS3) fail(op string, status int, code string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.errs == nil {
		f.errs = map[string]fakeErr{}
	}
	f.errs[op] = fakeErr{status, code}
}

// called reports whether op was called since the last reset.
func (f *fakeS3) called(op string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.calls, op)
}

// reset forgets the errors and the calls.
func (f *fakeS3) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errs, f.calls = nil, nil
}

// newFakeS3 serves a fakeS3 and returns a backend on it, without retries, and with parts of
// 4 bytes so a few bytes make a multipart transfer.
func newFakeS3(t *testing.T) (*S3Backend, *fakeS3) {
	t.Helper()
	f := &fakeS3{body: "hello world"}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	oldPart, oldCopyPart, oldThreshold := partSize, copyPartSize, multipartCopyThreshold
	partSize, copyPartSize, multipartCopyThreshold = 4, 4, 8
	t.Cleanup(func() { partSize, copyPartSize, multipartCopyThreshold = oldPart, oldCopyPart, oldThreshold })
	client := s3.New(s3.Options{
		Region:       "us-east-1",
		BaseEndpoint: aws.String(srv.URL),
		UsePathStyle: true,
		Retryer:      aws.NopRetryer{},
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "AKID", SecretAccessKey: "secret"}, nil
		}),
	})
	cfg := S3Config{Bucket: "bucket"}
	return &S3Backend{client: client, presign: newPresignClient(client, cfg), cfg: cfg}, f
}

// logTo sends slog to a buffer for the test.
func logTo(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestFakeS3Reads(t *testing.T) {
	ctx := context.Background()
	b, f := newFakeS3(t)

	f.meta = map[string]string{"sha256": strings.Repeat("ab", 32)}
	info, err := b.Stat(ctx, "k")
	if err != nil || info.Size != 11 || info.Sha256 != strings.Repeat("ab", 32) || info.ETag != `"etag"` {
		t.Fatalf("Stat = %+v, %v", info, err)
	}
	f.fail("HeadObject", http.StatusNotFound, "NotFound")
	if _, err := b.Stat(ctx, "k"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Stat of a missing key = %v", err)
	}
	if _, err := b.Open(ctx, "k"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Open of a missing key = %v", err)
	}
	f.fail("HeadObject", http.StatusInternalServerError, "InternalError")
	if _, err := b.Stat(ctx, "k"); err == nil || errors.Is(err, ErrNotExist) || !strings.Contains(err.Error(), "s3: stat k in bucket bucket") {
		t.Fatalf("Stat on a failing store = %v", err)
	}
	f.reset()

	if got, err := b.Get(ctx, "k"); err != nil || string(got) != "hello world" {
		t.Fatalf("Get = %q, %v", got, err)
	}
	f.fail("GetObject", http.StatusNotFound, "NoSuchKey")
	if _, err := b.Get(ctx, "k"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Get of a missing key = %v", err)
	}
	f.fail("GetObject", http.StatusInternalServerError, "InternalError")
	if _, err := b.Get(ctx, "k"); err == nil || errors.Is(err, ErrNotExist) {
		t.Fatalf("Get on a failing store = %v", err)
	}
}

func TestFakeS3LazyObject(t *testing.T) {
	ctx := context.Background()
	b, f := newFakeS3(t)
	o, err := b.Open(ctx, "k")
	if err != nil {
		t.Fatal(err)
	}
	if o.(Described).Info().Size != 11 {
		t.Fatalf("Info = %+v", o.(Described).Info())
	}
	if n, err := o.Read(nil); n != 0 || err != nil {
		t.Fatalf("Read(nil) = %d, %v", n, err)
	}
	p := make([]byte, 5)
	if n, err := o.Read(p); n != 5 || err != nil || string(p) != "hello" {
		t.Fatalf("Read = %d %q %v", n, p[:n], err)
	}
	// Seeking drops the open body: the next read starts a ranged GetObject there.
	for _, c := range []struct {
		offset int64
		whence int
		want   int64
	}{{6, io.SeekStart, 6}, {-5, io.SeekEnd, 6}, {0, io.SeekCurrent, 6}} {
		if pos, err := o.Seek(c.offset, c.whence); pos != c.want || err != nil {
			t.Fatalf("Seek(%d, %d) = %d, %v", c.offset, c.whence, pos, err)
		}
	}
	rest, err := io.ReadAll(o)
	if err != nil || string(rest) != "world" {
		t.Fatalf("read after Seek = %q, %v", rest, err)
	}
	if n, err := o.Read(p); n != 0 || err != io.EOF {
		t.Fatalf("Read at the end = %d, %v", n, err)
	}
	if _, err := o.Seek(0, 42); err == nil {
		t.Fatal("Seek with an invalid whence")
	}
	if _, err := o.Seek(-1, io.SeekStart); err == nil {
		t.Fatal("Seek before the start")
	}
	// Close an object with a body still open.
	if _, err := o.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if _, err := o.Read(p[:1]); err != nil {
		t.Fatal(err)
	}
	if err := o.Close(); err != nil {
		t.Fatal(err)
	}
	if err := o.Close(); err != nil {
		t.Fatal(err)
	}
	f.fail("GetObject", http.StatusInternalServerError, "InternalError")
	if _, err := o.Read(p); err == nil {
		t.Fatal("Read on a failing store")
	}
}

func TestFakeS3Listings(t *testing.T) {
	ctx := context.Background()
	b, f := newFakeS3(t)
	logs := logTo(t)

	f.keys = []string{"p/a", "p/dir/", "p/dir/b"}
	var walked []string
	if err := b.Walk(ctx, "p", func(key string, _ Entry) error { walked = append(walked, key); return nil }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(walked, []string{"p/a", "p/dir/b"}) {
		t.Fatalf("Walk = %v (directory markers are skipped)", walked)
	}
	stop := errors.New("stop")
	if err := b.Walk(ctx, "p", func(string, Entry) error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("Walk with a failing fn = %v", err)
	}
	f.keys = nil
	if err := b.Walk(ctx, "p", func(string, Entry) error { return nil }); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Walk of an empty prefix = %v", err)
	}

	// A missing bucket is logged: the likely misconfiguration behind a failed listing.
	f.fail("ListObjectsV2", http.StatusNotFound, "NoSuchBucket")
	if _, err := b.List(ctx, "p"); err == nil {
		t.Fatal("List of a missing bucket")
	}
	if !strings.Contains(logs.String(), `msg="bucket does not exist" bucket=bucket`) {
		t.Fatalf("no log of the missing bucket:\n%s", logs)
	}
	if err := b.Walk(ctx, "p", func(string, Entry) error { return nil }); err == nil {
		t.Fatal("Walk of a missing bucket")
	}
	if err := b.DeletePrefix(ctx, "p"); err == nil {
		t.Fatal("DeletePrefix of a missing bucket")
	}
	f.reset()

	f.keys = []string{"p/a"}
	if err := b.DeletePrefix(ctx, "p"); err != nil || !f.called("DeleteObjects") {
		t.Fatalf("DeletePrefix = %v", err)
	}
	f.delErrors = true
	if err := b.DeletePrefix(ctx, "p"); err == nil || !strings.Contains(err.Error(), "key=p/a code=AccessDenied") {
		t.Fatalf("DeletePrefix with a refused key = %v", err)
	}
	f.delErrors = false
	f.fail("DeleteObjects", http.StatusInternalServerError, "InternalError")
	if err := b.DeletePrefix(ctx, "p"); err == nil {
		t.Fatal("DeletePrefix on a failing store")
	}
	f.reset()
	f.keys = nil
	if err := b.DeletePrefix(ctx, "p"); err != nil || f.called("DeleteObjects") {
		t.Fatalf("DeletePrefix of an empty prefix = %v", err)
	}

	f.fail("DeleteObject", http.StatusNotFound, "NoSuchKey")
	if err := b.Delete(ctx, "k"); err != nil {
		t.Fatalf("Delete of a missing key = %v", err)
	}
	f.fail("DeleteObject", http.StatusForbidden, "AccessDenied")
	if err := b.Delete(ctx, "k"); err == nil {
		t.Fatal("Delete refused")
	}
}

func TestFakeS3Puts(t *testing.T) {
	ctx := context.Background()
	b, f := newFakeS3(t)
	logs := logTo(t)
	const body = "0123456789" // 3 parts of 4 bytes

	f.fail("PutObject", http.StatusForbidden, "AccessDenied")
	if err := b.Put(ctx, "k", strings.NewReader("abc"), 3, PutOptions{}); err == nil {
		t.Fatal("PutObject refused")
	}
	if err := b.PutIfAbsent(ctx, "k", strings.NewReader("abc"), -1, PutOptions{}); err == nil || errors.Is(err, ErrExists) {
		t.Fatalf("PutIfAbsent refused = %v", err)
	}
	f.fail("PutObject", http.StatusPreconditionFailed, "PreconditionFailed")
	if err := b.PutIfAbsent(ctx, "k", strings.NewReader("abc"), 3, PutOptions{}); !errors.Is(err, ErrExists) {
		t.Fatalf("PutIfAbsent of an existing key = %v", err)
	}
	f.reset()
	if err := b.PutIfAbsent(ctx, "k", iotest.ErrReader(errors.New("read")), -1, PutOptions{}); err == nil {
		t.Fatal("PutIfAbsent of a failing reader")
	}

	// A file (ReaderAt) and a stream, each failing at every step of the multipart upload.
	puts := map[string]func() error{
		"file":   func() error { return b.Put(ctx, "k", strings.NewReader(body), int64(len(body)), PutOptions{}) },
		"stream": func() error { return b.Put(ctx, "k", io.MultiReader(strings.NewReader(body)), -1, PutOptions{}) },
	}
	for name, put := range puts {
		f.reset()
		if err := put(); err != nil || !f.called("CompleteMultipartUpload") {
			t.Fatalf("%s: multipart Put = %v", name, err)
		}
		for _, step := range []string{"CreateMultipartUpload", "UploadPart", "CompleteMultipartUpload"} {
			f.reset()
			f.fail(step, http.StatusInternalServerError, "InternalError")
			if err := put(); err == nil {
				t.Fatalf("%s: multipart Put with %s failing", name, step)
			}
			if aborted := f.called("AbortMultipartUpload"); aborted != (step != "CreateMultipartUpload") {
				t.Fatalf("%s: %s failing: aborted = %v", name, step, aborted)
			}
		}
	}
	// A stream that fails after its first part, or at once.
	f.reset()
	broken := io.MultiReader(strings.NewReader(body), iotest.ErrReader(errors.New("read")))
	if err := b.Put(ctx, "k", broken, -1, PutOptions{}); err == nil || !f.called("AbortMultipartUpload") {
		t.Fatalf("Put of a stream failing midway = %v", err)
	}
	if err := b.Put(ctx, "k", iotest.ErrReader(errors.New("read")), -1, PutOptions{}); err == nil {
		t.Fatal("Put of a failing stream")
	}
	// An abort that fails is only logged.
	f.reset()
	f.fail("UploadPart", http.StatusInternalServerError, "InternalError")
	f.fail("AbortMultipartUpload", http.StatusInternalServerError, "InternalError")
	if err := puts["file"](); err == nil {
		t.Fatal("multipart Put with UploadPart failing")
	}
	if !strings.Contains(logs.String(), "aborting a multipart upload failed") {
		t.Fatalf("no log of the failed abort:\n%s", logs)
	}
}

func TestFakeS3Copies(t *testing.T) {
	ctx := context.Background()
	b, f := newFakeS3(t)
	f.meta = map[string]string{"sha256": strings.Repeat("cd", 32)}

	// Copy: Stat, then CopyObject for 11 bytes... over the threshold of 8: a multipart copy.
	if err := b.Copy(ctx, "src", "dst"); err != nil || !f.called("UploadPartCopy") {
		t.Fatalf("multipart Copy = %v", err)
	}
	f.reset()
	if err := b.CopySized(ctx, "src", "dst", Info{Size: 3}); err != nil || !f.called("CopyObject") {
		t.Fatalf("single CopySized = %v", err)
	}
	f.fail("HeadObject", http.StatusNotFound, "NotFound")
	if err := b.Copy(ctx, "src", "dst"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Copy of a missing key = %v", err)
	}
	// Without the SHA-256, the multipart copy reads it from the source, and fails with it.
	if err := b.CopySized(ctx, "src", "dst", Info{Size: 11}); !errors.Is(err, ErrNotExist) {
		t.Fatalf("multipart CopySized of a missing key = %v", err)
	}
	f.reset()

	f.fail("CopyObject", http.StatusForbidden, "ObjectNotInActiveTierError")
	if err := b.CopySized(ctx, "src", "dst", Info{Size: 3}); err == nil || !strings.Contains(err.Error(), "isn't in the active tier") {
		t.Fatalf("copy of an archived object = %v", err)
	}
	f.fail("CopyObject", http.StatusInternalServerError, "InternalError")
	if err := b.CopySized(ctx, "src", "dst", Info{Size: 3}); err == nil || !strings.Contains(err.Error(), "s3: copy src to dst") {
		t.Fatalf("copy on a failing store = %v", err)
	}
	for _, step := range []string{"CreateMultipartUpload", "UploadPartCopy"} {
		f.reset()
		f.fail(step, http.StatusInternalServerError, "InternalError")
		if err := b.CopySized(ctx, "src", "dst", Info{Size: 11, Sha256: strings.Repeat("cd", 32)}); err == nil {
			t.Fatalf("multipart copy with %s failing", step)
		}
		if aborted := f.called("AbortMultipartUpload"); aborted != (step == "UploadPartCopy") {
			t.Fatalf("%s failing: aborted = %v", step, aborted)
		}
	}
}

func TestFakeS3PutFile(t *testing.T) {
	ctx := context.Background()
	b, f := newFakeS3(t)
	if err := b.PutFile(ctx, "k", filepath.Join(t.TempDir(), "missing"), PutOptions{}); err == nil {
		t.Fatal("PutFile of a missing file")
	}
	local := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(local, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.fail("PutObject", http.StatusInternalServerError, "InternalError")
	if err := b.PutFile(ctx, "k", local, PutOptions{}); err == nil {
		t.Fatal("PutFile on a failing store")
	}
	if _, err := os.Stat(local); err != nil {
		t.Fatal("the local file is removed after a failure")
	}
	f.reset()
	if err := b.PutFile(ctx, "k", local, PutOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(local); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("PutFile keeps the local file")
	}
}

func TestFakeS3NewAmazonS3(t *testing.T) {
	f := &fakeS3{}
	srv := httptest.NewServer(f)
	defer srv.Close()
	t.Setenv("AWS_ACCESS_KEY_ID", "AKID")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_MAX_ATTEMPTS", "1")
	t.Setenv("AWS_INSECURE_SKIP_VERIFY", "true")
	logs := logTo(t)
	ctx := context.Background()
	cfg := S3Config{Bucket: "bucket", Region: "us-east-1", Endpoint: srv.URL, PathStyle: true, CheckWrite: true}

	b, err := NewAmazonS3(ctx, cfg)
	if err != nil || !f.called("PutObject") || !f.called("DeleteObject") {
		t.Fatalf("NewAmazonS3 = %v", err)
	}
	if b.cfg.Bucket != "bucket" || !strings.Contains(logs.String(), "AWS_INSECURE_SKIP_VERIFY=true") {
		t.Fatalf("no warning about AWS_INSECURE_SKIP_VERIFY:\n%s", logs)
	}
	for _, c := range []struct{ op, want string }{
		{"HeadBucket", "is not reachable"},
		{"PutObject", "is not writable"},
		{"DeleteObject", "refuses deletes"},
	} {
		f.reset()
		f.fail(c.op, http.StatusForbidden, "AccessDenied")
		if _, err := NewAmazonS3(ctx, cfg); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("NewAmazonS3 with %s refused = %v", c.op, err)
		}
	}
}

// TestNewAmazonS3WriteHangs: a store that answers HeadBucket but never answers the test write
// (SeaweedFS that cannot grow a volume) gets an error that says so.
func TestNewAmazonS3WriteHangs(t *testing.T) {
	release := make(chan struct{}) // closed at the end of the test, so that srv.Close returns
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			select { // never answers
			case <-r.Context().Done():
			case <-release:
			}
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	defer close(release)
	t.Setenv("AWS_ACCESS_KEY_ID", "AKID")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_MAX_ATTEMPTS", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	cfg := S3Config{Bucket: "bucket", Region: "us-east-1", Endpoint: srv.URL, PathStyle: true, CheckWrite: true}

	_, err := NewAmazonS3(ctx, cfg)
	if err == nil || !strings.Contains(err.Error(), "is not writable: it answers reads but the test write got no answer in time") {
		t.Fatalf("NewAmazonS3 = %v", err)
	}
}

func TestSdkLogger(t *testing.T) {
	logs := logTo(t)
	sdkLogger.Logf("WARN", "retrying %d", 1)
	sdkLogger.Logf("DEBUG", "no checksum")
	out := logs.String()
	if !strings.Contains(out, `level=WARN msg="s3 sdk: retrying 1"`) || !strings.Contains(out, `level=DEBUG msg="s3 sdk: no checksum"`) {
		t.Fatalf("sdk logs:\n%s", out)
	}
}
