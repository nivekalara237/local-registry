package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

func TestS3Keys(t *testing.T) {
	for _, c := range []struct {
		prefix, key, full, dir string
	}{
		{"", "bin.local/assets", "bin.local/assets", "bin.local/assets/"},
		{"", "", "", ""},
		{"reg", "bin.local/assets", "reg/bin.local/assets", "reg/bin.local/assets/"},
		{"/reg/", "", "reg", "reg/"},
	} {
		cfg := S3Config{Prefix: c.prefix}
		if got := aws.ToString(cfg.fullKey(c.key)); got != c.full {
			t.Errorf("fullKey(%q, %q) = %q, want %q", c.prefix, c.key, got, c.full)
		}
		if got := cfg.dirKey(c.key); got != c.dir {
			t.Errorf("dirKey(%q, %q) = %q, want %q", c.prefix, c.key, got, c.dir)
		}
		if c.key != "" {
			if got := cfg.relKey(c.full); got != c.key {
				t.Errorf("relKey(%q, %q) = %q, want %q", c.prefix, c.full, got, c.key)
			}
		}
	}
}

func TestS3ListEntries(t *testing.T) {
	dir := "reg/bin.local/assets/binaries/"
	out := &s3.ListObjectsV2Output{
		CommonPrefixes: []types.CommonPrefix{{Prefix: aws.String(dir + "gitlab/")}, {Prefix: aws.String(dir + "github/")}},
		Contents: []types.Object{
			{Key: aws.String(dir)}, // directory marker
			{Key: aws.String(dir + "index.json"), Size: aws.Int64(3)},
		},
	}
	got := listEntries(dir, out)
	want := []Entry{{Name: "gitlab", IsDir: true}, {Name: "github", IsDir: true}, {Name: "index.json", Size: 3}}
	if !slices.Equal(got, want) {
		t.Fatalf("listEntries = %+v, want %+v", got, want)
	}
}

func TestS3HexChecksum(t *testing.T) {
	for b64, want := range map[string]string{
		"47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=":   "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", // empty file
		"47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=-3": "",                                                                 // composite: multipart
		"":     "",
		"AAAA": "",
	} {
		if got := hexChecksum(b64); got != want {
			t.Errorf("hexChecksum(%q) = %q, want %q", b64, got, want)
		}
	}
}

// offlineS3 is an S3Backend whose client never reaches the network: enough to sign URLs.
func offlineS3(cfg S3Config) *S3Backend {
	opts := s3.Options{
		Region:       "eu-west-3",
		UsePathStyle: cfg.PathStyle,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret"}, nil
		}),
	}
	if cfg.Endpoint != "" {
		opts.BaseEndpoint = aws.String(cfg.Endpoint)
	}
	client := s3.New(opts)
	return &S3Backend{client: client, presign: newPresignClient(client, cfg), cfg: cfg}
}

func TestS3SignedURL(t *testing.T) {
	ctx := context.Background()
	b := offlineS3(S3Config{Bucket: "bucket", Prefix: "reg"})
	if !b.Caps().SignedURL {
		t.Fatal("Caps reports no signed URLs")
	}
	raw, err := b.SignedURL(ctx, "bin.local/assets/binaries/p/v/my tool.tar.gz", "my tool.tar.gz", 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Host != "bucket.s3.eu-west-3.amazonaws.com" || u.Path != "/reg/bin.local/assets/binaries/p/v/my tool.tar.gz" {
		t.Fatalf("URL = %s", raw)
	}
	if q.Get("X-Amz-Expires") != "300" || q.Get("X-Amz-Signature") == "" ||
		q.Get("response-content-disposition") != `attachment; filename="my tool.tar.gz"` ||
		q.Get("response-content-type") != "application/octet-stream" {
		t.Fatalf("query = %v", q)
	}
	if strings.Contains(raw, "secret") {
		t.Fatal("the secret key is in the URL")
	}
	for _, ttl := range []time.Duration{30 * time.Second, 8 * 24 * time.Hour} {
		if _, err := b.SignedURL(ctx, "k", "f", ttl); err == nil {
			t.Errorf("ttl %s accepted", ttl)
		}
	}

	// A compatible store, path style; signed URLs name the public endpoint when it is set.
	for _, c := range []struct{ public, host string }{{"", "minio:9000"}, {"https://files.example.com", "files.example.com"}} {
		b := offlineS3(S3Config{Bucket: "bucket", Endpoint: "http://minio:9000", PathStyle: true, PublicEndpoint: c.public})
		raw, err := b.SignedURL(ctx, "k", "k", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if u, _ := url.Parse(raw); u.Host != c.host || u.Path != "/bucket/k" {
			t.Errorf("public endpoint %q: URL = %s", c.public, raw)
		}
	}
}

func TestRunParts(t *testing.T) {
	var running, most int32
	var mu sync.Mutex
	parts, err := runParts(context.Background(), 10, func(ctx context.Context, i int) (*string, error) {
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		return aws.String(fmt.Sprint("etag-", i)), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if most > partConcurrency || most < 2 {
		t.Fatalf("%d parts at once, want 2 to %d", most, partConcurrency)
	}
	for i, p := range parts {
		if aws.ToInt32(p.PartNumber) != int32(i+1) || aws.ToString(p.ETag) != fmt.Sprint("etag-", i) {
			t.Fatalf("part %d = %d %s", i, aws.ToInt32(p.PartNumber), aws.ToString(p.ETag))
		}
	}

	_, err = runParts(context.Background(), 10, func(ctx context.Context, i int) (*string, error) {
		if i == 2 {
			return nil, errors.New("part failed")
		}
		return aws.String("e"), nil
	})
	if err == nil || err.Error() != "part failed" {
		t.Fatalf("runParts err = %v", err)
	}
}

func TestS3PutError(t *testing.T) {
	b := &S3Backend{cfg: S3Config{Bucket: "b"}}
	for _, c := range []struct {
		code     string
		ifAbsent bool
		exists   bool
	}{
		{"PreconditionFailed", true, true},
		{"ConditionalRequestConflict", true, true},
		{"PreconditionFailed", false, false},
		{"AccessDenied", true, false},
		{"EntityTooLarge", false, false},
	} {
		err := b.putError(&smithy.GenericAPIError{Code: c.code}, "k", c.ifAbsent)
		if err == nil || errors.Is(err, ErrExists) != c.exists {
			t.Errorf("putError(%s, ifAbsent %v) = %v; want ErrExists: %v", c.code, c.ifAbsent, err, c.exists)
		}
	}
}

// TestS3Backend runs against a real S3 endpoint (MinIO…) when LOCAL_REGISTRY_TEST_S3_ENDPOINT
// is set, with the AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY of that endpoint.
func TestS3Backend(t *testing.T) {
	endpoint := os.Getenv("LOCAL_REGISTRY_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("LOCAL_REGISTRY_TEST_S3_ENDPOINT is not set")
	}
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	ctx := context.Background()
	bucket := "lr-test-" + strings.ToLower(rand.Text()[:8])
	cfg := S3Config{Bucket: bucket, Prefix: "reg", Region: "us-east-1", Endpoint: endpoint, PathStyle: true, CheckWrite: true}
	client, err := newS3Client(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewAmazonS3(ctx, cfg); err == nil {
		t.Fatal("NewAmazonS3 accepted a missing bucket")
	}
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)}); err != nil {
		t.Fatal(err)
	}
	b, err := NewAmazonS3(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = b.DeletePrefix(ctx, "bin.local")
		_, _ = b.client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(bucket)})
	})

	for key, body := range map[string]string{
		"bin.local/assets/binaries/p/v1/a.bin":        "a",
		"bin.local/assets/binaries/p/v1/release.json": "{}",
		"bin.local/assets/binaries/p/v10/a.bin":       "ten",
		"bin.local/assets/binaries/p/index.json":      "[]",
	} {
		if err := b.Put(ctx, key, strings.NewReader(body), int64(len(body)), PutOptions{}); err != nil {
			t.Fatal(err)
		}
	}

	if got, err := b.Get(ctx, "bin.local/assets/binaries/p/v10/a.bin"); err != nil || string(got) != "ten" {
		t.Fatalf("Get = %q, %v", got, err)
	}
	entries, err := b.List(ctx, "bin.local/assets/binaries/p")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"index.json", "v1", "v10"}) {
		t.Fatalf("List = %v", names)
	}
	if _, err := b.List(ctx, "bin.local/assets/binaries/none"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("List of a missing prefix: %v", err)
	}

	var walked []string
	if err := b.Walk(ctx, "bin.local/assets/binaries/p/v1", func(key string, _ Entry) error {
		walked = append(walked, key)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(walked)
	if !slices.Equal(walked, []string{"bin.local/assets/binaries/p/v1/a.bin", "bin.local/assets/binaries/p/v1/release.json"}) {
		t.Fatalf("Walk = %v", walked)
	}

	err = b.PutIfAbsent(ctx, "bin.local/assets/binaries/p/v1/release.json", strings.NewReader("x"), 1, PutOptions{})
	if !errors.Is(err, ErrExists) {
		t.Fatalf("PutIfAbsent on an existing key: %v", err)
	}

	local := filepath.Join(t.TempDir(), "upload")
	if err := os.WriteFile(local, []byte("up"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := b.PutFile(ctx, "bin.local/.uploads/p/v2/up.bin", local, PutOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(local); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("PutFile left the local file: %v", err)
	}

	if err := b.DeletePrefix(ctx, "bin.local/assets/binaries/p/v1"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := DirExists(ctx, b, "bin.local/assets/binaries/p/v1"); ok {
		t.Fatal("DeletePrefix left v1")
	}
	if ok, _ := Exists(ctx, b, "bin.local/assets/binaries/p/v10/a.bin"); !ok {
		t.Fatal("DeletePrefix of v1 removed v10")
	}
	if err := b.DeletePrefix(ctx, ""); err == nil {
		t.Fatal("DeletePrefix of the whole bucket accepted")
	}
	if _, err := b.Get(ctx, "bin.local/none"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Get of a missing key: %v", err)
	}
	if _, err := b.Stat(ctx, "bin.local/none"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Stat of a missing key: %v", err)
	}
	if err := b.Delete(ctx, "bin.local/none"); err != nil {
		t.Fatalf("Delete of a missing key: %v", err)
	}

	// The SHA-256 given at write is checked by S3, kept, and read back by Stat, also after Copy.
	body := "checked body"
	sum := sha256.Sum256([]byte(body))
	want := hex.EncodeToString(sum[:])
	if err := b.Put(ctx, "bin.local/sha/a", strings.NewReader(body), int64(len(body)), PutOptions{Sha256: want}); err != nil {
		t.Fatal(err)
	}
	if err := b.Copy(ctx, "bin.local/sha/a", "bin.local/sha/b"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"bin.local/sha/a", "bin.local/sha/b"} {
		if info, err := b.Stat(ctx, key); err != nil || info.Sha256 != want {
			t.Errorf("Stat(%s).Sha256 = %q, %v; want %q", key, info.Sha256, err, want)
		}
	}
	other := sha256.Sum256([]byte("other"))
	if err := b.Put(ctx, "bin.local/sha/bad", strings.NewReader(body), int64(len(body)), PutOptions{Sha256: hex.EncodeToString(other[:])}); err == nil {
		t.Error("Put with a wrong sha256 accepted")
	}

	// Multipart upload and copy, with small parts (S3's minimum part is 5 MiB).
	oldPart, oldCopyPart, oldThreshold := partSize, copyPartSize, multipartCopyThreshold
	partSize, copyPartSize, multipartCopyThreshold = 5<<20, 5<<20, 6<<20
	t.Cleanup(func() { partSize, copyPartSize, multipartCopyThreshold = oldPart, oldCopyPart, oldThreshold })
	big := strings.Repeat("0123456789abcdef", (12<<20)/16+3) // 12 MiB and a bit: 3 parts
	for name, size := range map[string]int64{"known": int64(len(big)), "unknown": -1} {
		key := "bin.local/big/" + name
		if err := b.Put(ctx, key, strings.NewReader(big), size, PutOptions{}); err != nil {
			t.Fatalf("multipart Put (%s size): %v", name, err)
		}
		if got, err := b.Get(ctx, key); err != nil || string(got) != big {
			t.Fatalf("multipart Put (%s size): got %d bytes, %v", name, len(got), err)
		}
	}
	if err := b.Put(ctx, "bin.local/small", strings.NewReader("tiny"), -1, PutOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := b.Copy(ctx, "bin.local/big/known", "bin.local/big/copy"); err != nil {
		t.Fatalf("multipart Copy: %v", err)
	}
	if got, err := b.Get(ctx, "bin.local/big/copy"); err != nil || string(got) != big {
		t.Fatalf("multipart Copy: got %d bytes, %v", len(got), err)
	}

	// The SHA-256 of a multipart object lives in its metadata, and every copy keeps it.
	bigSum := sha256.Sum256([]byte(big))
	bigSha := hex.EncodeToString(bigSum[:])
	stat := func(key string) string {
		t.Helper()
		info, err := b.Stat(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		return info.Sha256
	}
	if got := stat("bin.local/big/known"); got != "" {
		t.Fatalf("multipart object without a sha256: Stat = %q", got)
	}
	for name, size := range map[string]int64{"file": int64(len(big)), "stream": -1} {
		key := "bin.local/sha/" + name
		var r io.Reader = strings.NewReader(big)
		if size < 0 {
			r = io.MultiReader(r) // no ReaderAt: putParts
		}
		if err := b.Put(ctx, key, r, size, PutOptions{Sha256: bigSha}); err != nil {
			t.Fatalf("multipart Put with sha256 (%s): %v", name, err)
		}
		if got := stat(key); got != bigSha {
			t.Fatalf("multipart Put with sha256 (%s): Stat = %q, want %q", name, got, bigSha)
		}
	}
	if err := b.Copy(ctx, "bin.local/sha/file", "bin.local/sha/copy"); err != nil {
		t.Fatal(err)
	}
	if got := stat("bin.local/sha/copy"); got != bigSha {
		t.Fatalf("multipart Copy: Stat = %q, want %q", got, bigSha)
	}
	// Without the sha256 in known, the multipart copy reads it from the source.
	if err := b.CopySized(ctx, "bin.local/sha/file", "bin.local/sha/sized", Info{Size: int64(len(big))}); err != nil {
		t.Fatal(err)
	}
	if got := stat("bin.local/sha/sized"); got != bigSha {
		t.Fatalf("CopySized without sha256: Stat = %q, want %q", got, bigSha)
	}
	// A multipart object small enough for one CopyObject: its metadata is copied too.
	mid := big[:(5<<20)+(512<<10)] // 5.5 MiB: 2 parts, under the copy threshold
	midSum := sha256.Sum256([]byte(mid))
	midSha := hex.EncodeToString(midSum[:])
	if err := b.Put(ctx, "bin.local/sha/mid", strings.NewReader(mid), int64(len(mid)), PutOptions{Sha256: midSha}); err != nil {
		t.Fatal(err)
	}
	if err := b.Copy(ctx, "bin.local/sha/mid", "bin.local/sha/mid-copy"); err != nil {
		t.Fatal(err)
	}
	if got := stat("bin.local/sha/mid-copy"); got != midSha {
		t.Fatalf("single Copy of a multipart object: Stat = %q, want %q", got, midSha)
	}
	// Invalid metadata, written by hand, is ignored.
	if _, err := b.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(bucket), Key: cfg.fullKey("bin.local/sha/bad-meta"),
		Body: strings.NewReader("x"), Metadata: map[string]string{metaSha256: "not-a-sha"},
	}); err != nil {
		t.Fatal(err)
	}
	if got := stat("bin.local/sha/bad-meta"); got != "" {
		t.Fatalf("invalid metadata: Stat = %q", got)
	}

	// A signed URL downloads the object, whole or a range; tampered, it is refused.
	signed, err := b.SignedURL(ctx, "bin.local/sha/mid", "mid.bin", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	fetch := func(u string, header map[string]string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range header {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res, string(body)
	}
	if res, body := fetch(signed, nil); res.StatusCode != http.StatusOK || body != mid {
		t.Fatalf("signed URL: %d, %d bytes", res.StatusCode, len(body))
	}
	if res, body := fetch(signed, map[string]string{"Range": "bytes=2-5"}); res.StatusCode != http.StatusPartialContent || body != mid[2:6] {
		t.Fatalf("signed URL with Range: %d %q", res.StatusCode, body)
	}
	if res, _ := fetch(strings.Replace(signed, "mid", "big/known", 1), nil); res.StatusCode != http.StatusForbidden {
		t.Fatalf("tampered signed URL: %d", res.StatusCode)
	}

	// Open reads lazily with ranged GetObjects, as the proxy downloads do.
	o, err := b.Open(ctx, "bin.local/sha/mid")
	if err != nil {
		t.Fatal(err)
	}
	if o.(Described).Info().Sha256 != midSha {
		t.Fatalf("Open: Info = %+v", o.(Described).Info())
	}
	if _, err := o.Seek(-6, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	if tail, err := io.ReadAll(o); err != nil || string(tail) != mid[len(mid)-6:] {
		t.Fatalf("Open: read after Seek = %q, %v", tail, err)
	}
	if _, err := o.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if all, err := io.ReadAll(o); err != nil || string(all) != mid {
		t.Fatalf("Open: read all = %d bytes, %v", len(all), err)
	}
	if err := o.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Open(ctx, "bin.local/none"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Open of a missing key = %v", err)
	}
	if _, err := b.Get(ctx, "bin.local/none"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Get of a missing key = %v", err)
	}
	if err := b.Delete(ctx, "bin.local/none"); err != nil {
		t.Fatalf("Delete of a missing key = %v", err)
	}

	// A bucket that does not exist: listings fail, they do not look empty.
	missing := &S3Backend{client: client, cfg: S3Config{Bucket: bucket + "-missing"}}
	if _, err := missing.List(ctx, "bin.local"); err == nil || errors.Is(err, ErrNotExist) {
		t.Fatalf("List of a missing bucket = %v", err)
	}
}

func TestShaMetadata(t *testing.T) {
	sum := sha256.Sum256([]byte("a"))
	sha := hex.EncodeToString(sum[:])
	if m := shaMetadata(strings.ToUpper(sha)); m[metaSha256] != sha {
		t.Fatalf("shaMetadata = %v", m)
	}
	for _, bad := range []string{"", "zz", sha[:10]} {
		if m := shaMetadata(bad); m != nil {
			t.Fatalf("shaMetadata(%q) = %v", bad, m)
		}
	}
	for _, c := range []struct {
		meta map[string]string
		want string
	}{
		{map[string]string{"sha256": sha}, sha},
		{map[string]string{"Sha256": sha}, sha}, // a store that keeps the case
		{map[string]string{"sha256": "not-a-sha"}, ""},
		{map[string]string{"other": sha}, ""},
	} {
		if got := metadataSha256(c.meta); got != c.want {
			t.Errorf("metadataSha256(%v) = %q, want %q", c.meta, got, c.want)
		}
	}
	if got := metadataSha256(nil); got != "" {
		t.Fatalf("metadataSha256(nil) = %q", got)
	}
}

// TestNewAmazonS3Unreachable: an endpoint that refuses connections fails the startup check.
func TestNewAmazonS3Unreachable(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_MAX_ATTEMPTS", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := NewAmazonS3(ctx, S3Config{Bucket: "b", Region: "us-east-1", Endpoint: "http://127.0.0.1:1", PathStyle: true})
	if err == nil || !strings.Contains(err.Error(), "bucket b is not reachable") {
		t.Fatalf("NewAmazonS3 = %v", err)
	}
}
