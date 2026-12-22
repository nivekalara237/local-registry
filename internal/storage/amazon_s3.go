package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"github.com/aws/smithy-go/logging"
)

// S3Config is where an S3Backend stores its keys. Credentials are not part of it: they come
// from the default chain of the AWS SDK (AWS_* variables, AWS_PROFILE, IAM role).
type S3Config struct {
	Bucket     string
	Prefix     string // prepended to every key, without its leading and trailing "/"
	Region     string
	Endpoint   string // empty: AWS; otherwise MinIO, OVHcloud, DigitalOcean Spaces...
	PathStyle  bool   // true for MinIO and some compatible stores
	CheckWrite bool   // also check write access at startup
	// PublicEndpoint is the endpoint written in signed URLs, when clients reach the bucket at
	// another address than the server (http://minio:9000 inside Docker); empty: Endpoint.
	PublicEndpoint string
}

// S3Backend stores keys as objects of an S3 bucket (AWS S3 or a compatible store). A
// "directory" is a key prefix: there is no rename, and publishing copies (see Promote).
type S3Backend struct {
	client  *s3.Client
	presign *s3.PresignClient
	cfg     S3Config
}

// Sizes of the S3 transfers; variables so tests can use small objects.
var (
	// multipartCopyThreshold is the largest object copied with one CopyObject (which accepts up
	// to 5 GiB); beyond, the copy is multipart, its parts sent partConcurrency at a time.
	multipartCopyThreshold int64 = 512 << 20
	// partSize is the part of a multipart upload: an object of known size up to it is sent
	// with one PutObject. 10000 parts make objects up to 640 GiB.
	partSize int64 = 64 << 20
	// copyPartSize is the part of a multipart copy.
	copyPartSize int64 = 512 << 20
)

// responseHeaderTimeout bounds the wait for an answer from the endpoint: an endpoint that
// accepts connections but never answers fails instead of blocking. The body itself (a long
// download) is not bounded.
const responseHeaderTimeout = 2 * time.Minute

func (c S3Config) clearPrefix() string {
	if c.Prefix != "" {
		return strings.Trim(c.Prefix, "/")
	}
	return c.Prefix
}

// fullKey is key under the configured Prefix: the key of the object in the bucket.
func (c S3Config) fullKey(key string) *string {
	return aws.String(path.Join(c.clearPrefix(), key))
}

// dirKey is the S3 prefix of the objects under the directory prefix: the full key with a
// trailing "/", so "p/v1" never matches "p/v10"; "" with no Prefix is the whole bucket.
func (c S3Config) dirKey(prefix string) string {
	k := aws.ToString(c.fullKey(prefix))
	if k == "" || k == "." {
		return ""
	}
	return k + "/"
}

// relKey turns the full key of an object back into a key relative to the backend root.
func (c S3Config) relKey(objectKey string) string {
	return strings.TrimPrefix(objectKey, c.dirKey(""))
}

// listEntries turns one page of a delimited listing of dir (a dirKey) into the direct
// children of dir: names relative to dir, with no trailing "/". The directory marker some
// tools write (an object named dir itself) is left out.
func listEntries(dir string, out *s3.ListObjectsV2Output) []Entry {
	var entries []Entry
	for _, cprefix := range out.CommonPrefixes {
		name := strings.TrimSuffix(strings.TrimPrefix(aws.ToString(cprefix.Prefix), dir), "/")
		if name == "" || strings.Contains(name, "/") {
			continue
		}
		entries = append(entries, Entry{Name: name, IsDir: true})
	}
	for _, object := range out.Contents {
		name := strings.TrimPrefix(aws.ToString(object.Key), dir)
		if name == "" || strings.Contains(name, "/") {
			continue
		}
		entries = append(entries, Entry{
			Name:    name,
			Size:    aws.ToInt64(object.Size),
			ModTime: aws.ToTime(object.LastModified),
		})
	}
	return entries
}

func (b *S3Backend) Name() string {
	return "s3"
}

// PutFile uploads the local file at localPath to key, then removes localPath.
func (b *S3Backend) PutFile(ctx context.Context, key, localPath string, opts PutOptions) error {
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if err := b.Put(ctx, key, f, info.Size(), opts); err != nil {
		return err
	}
	_ = f.Close()
	return os.Remove(localPath)
}

// NewAmazonS3 returns a backend on cfg.Bucket. It checks that the bucket is reachable with
// HeadBucket and, with cfg.CheckWrite, that a test object can be written and deleted; ctx
// bounds these checks. Credentials come from the default chain of the AWS SDK.
func NewAmazonS3(ctx context.Context, cfg S3Config) (*S3Backend, error) {
	svc, err := newS3Client(ctx, cfg)
	if err != nil {
		return nil, err
	}
	backend := &S3Backend{
		client:  svc,
		presign: newPresignClient(svc, cfg),
		cfg:     cfg,
	}

	if _, err := svc.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(cfg.Bucket)}); err != nil {
		return nil, fmt.Errorf("s3: bucket %s is not reachable: %w", cfg.Bucket, err)
	}
	if cfg.CheckWrite {
		key := "bin.local/.uploads-tmp/.check-" + rand.Text()
		if err := backend.Put(ctx, key, strings.NewReader("ok"), 2, PutOptions{}); err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				// HeadBucket answered: the store is reachable but never answered the write.
				return nil, fmt.Errorf("s3: bucket %s is not writable: it answers reads but the test write got no answer in time: "+
					"the store cannot write, check its logs (SeaweedFS: volume growth, free space): %w", cfg.Bucket, err)
			}
			return nil, fmt.Errorf("s3: bucket %s is not writable: %w", cfg.Bucket, err)
		}
		if err := backend.Delete(ctx, key); err != nil {
			return nil, fmt.Errorf("s3: bucket %s refuses deletes: %w", cfg.Bucket, err)
		}
	}
	return backend, nil
}

// sdkLogger sends the messages of the SDK to slog: its warnings as warnings, the rest (such as
// "Response has no supported checksum", at each download) at the debug level only.
var sdkLogger = logging.LoggerFunc(func(classification logging.Classification, format string, v ...any) {
	level := slog.LevelDebug
	if classification == logging.Warn {
		level = slog.LevelWarn
	}
	slog.Log(context.Background(), level, "s3 sdk: "+fmt.Sprintf(format, v...))
})

// newS3Client builds the S3 client of cfg: the SDK's HTTP client, with responseHeaderTimeout,
// and credentials from the default chain.
func newS3Client(ctx context.Context, cfg S3Config) (*s3.Client, error) {
	insecure := os.Getenv("AWS_INSECURE_SKIP_VERIFY") == "true"
	if insecure {
		slog.Warn("AWS_INSECURE_SKIP_VERIFY=true: the TLS certificate of the S3 endpoint is not verified; prefer AWS_CA_BUNDLE for a private CA")
	}
	httpClient := awshttp.NewBuildableClient().WithTransportOptions(func(tr *http.Transport) {
		tr.ResponseHeaderTimeout = responseHeaderTimeout
		if insecure {
			tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
		}
	})

	var opts []func(*config.LoadOptions) error
	opts = append(opts, config.WithRegion(cfg.Region), config.WithHTTPClient(httpClient), config.WithLogger(sdkLogger))

	sdkConfig, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("s3: loading the AWS configuration: %w", err)
	}

	return s3.NewFromConfig(sdkConfig, func(options *s3.Options) {
		if cfg.Endpoint != "" {
			options.BaseEndpoint = aws.String(cfg.Endpoint)
		}
		options.UsePathStyle = cfg.PathStyle
	}), nil
}

// notFound reports whether err is S3's answer for a missing key: NotFound (HEAD) or NoSuchKey.
func notFound(err error) bool {
	if apiErr, ok := errors.AsType[smithy.APIError](err); ok {
		switch apiErr.ErrorCode() {
		case "NotFound", "NoSuchKey":
			return true
		}
	}
	return false
}

// Stat runs HeadObject with ChecksumMode enabled. Sha256 is the hex SHA-256 of the object: its
// full ChecksumSHA256 (an object sent in one part, or copied in one CopyObject), else the one
// the server wrote in its metadata (a multipart object, see shaMetadata), else empty.
func (b *S3Backend) Stat(ctx context.Context, key string) (Info, error) {
	output, err := b.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket:       aws.String(b.cfg.Bucket),
		Key:          b.cfg.fullKey(key),
		ChecksumMode: types.ChecksumModeEnabled,
	})
	if err != nil {
		if notFound(err) {
			return Info{}, &fs.PathError{Op: "stat", Path: key, Err: ErrNotExist}
		}
		return Info{}, fmt.Errorf("s3: stat %s in bucket %s: %w", key, b.cfg.Bucket, err)
	}
	sum := hexChecksum(aws.ToString(output.ChecksumSHA256))
	if sum == "" {
		sum = metadataSha256(output.Metadata)
	}
	return Info{
		Sha256:  sum,
		Size:    aws.ToInt64(output.ContentLength),
		ModTime: aws.ToTime(output.LastModified),
		ETag:    aws.ToString(output.ETag),
	}, err
}

// hexChecksum turns the base64 ChecksumSHA256 of S3 into the hex form the registry uses. A
// composite checksum ("<base64>-<parts>", a checksum of the part checksums of a multipart
// object) is not the SHA-256 of the object: it gives "".
func hexChecksum(b64 string) string {
	sum, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(sum) != sha256.Size {
		return ""
	}
	return hex.EncodeToString(sum)
}

// metaSha256 is the user metadata (x-amz-meta-sha256) holding the hex SHA-256 of an object:
// a multipart object has no full SHA-256 checksum, only a composite one.
const metaSha256 = "sha256"

// shaMetadata is the metadata that records sha256Hex on an object; nil when sha256Hex is not a
// SHA-256, so an unknown checksum writes nothing.
func shaMetadata(sha256Hex string) map[string]string {
	if base64Checksum(sha256Hex) == "" {
		return nil
	}
	return map[string]string{metaSha256: strings.ToLower(sha256Hex)}
}

// metadataSha256 is the SHA-256 recorded by shaMetadata in meta, "" when absent or invalid. Keys
// are compared without case: compatible stores do not all lower them.
func metadataSha256(meta map[string]string) string {
	for k, v := range meta {
		if strings.EqualFold(k, metaSha256) && base64Checksum(v) != "" {
			return strings.ToLower(v)
		}
	}
	return ""
}

// base64Checksum is hexChecksum reversed: the ChecksumSHA256 of a hex SHA-256, "" if invalid.
func base64Checksum(sha256Hex string) string {
	sum, err := hex.DecodeString(sha256Hex)
	if err != nil || len(sum) != sha256.Size {
		return ""
	}
	return base64.StdEncoding.EncodeToString(sum)
}

// Open returns a lazy reader: Seek only records the offset, Read issues a ranged GetObject.
func (b *S3Backend) Open(ctx context.Context, key string) (Object, error) {
	info, err := b.Stat(ctx, key)
	if err != nil {
		return nil, err
	}
	return &lazyObject{
		b:    b,
		ctx:  ctx,
		key:  key,
		size: info.Size,
		info: info,
	}, nil
}

// Get downloads the whole object with one GetObject.
func (b *S3Backend) Get(ctx context.Context, key string) ([]byte, error) {
	res, err := b.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(b.cfg.Bucket),
		Key:    b.cfg.fullKey(key),
	})
	if err != nil {
		if notFound(err) {
			return nil, &fs.PathError{Op: "get", Path: key, Err: ErrNotExist}
		}
		return nil, fmt.Errorf("s3: get %s in bucket %s: %w", key, b.cfg.Bucket, err)
	}
	defer res.Body.Close()
	return io.ReadAll(res.Body)
}

// List runs ListObjectsV2 with the "/" delimiter: common prefixes are directories. A prefix
// with no object under it is an error wrapping ErrNotExist, as on disk.
func (b *S3Backend) List(ctx context.Context, prefix string) ([]Entry, error) {
	dir := b.cfg.dirKey(prefix)
	page := s3.NewListObjectsV2Paginator(b.client, &s3.ListObjectsV2Input{
		Bucket:    aws.String(b.cfg.Bucket),
		Prefix:    aws.String(dir),
		Delimiter: aws.String("/"),
	}) // pages of 1000, the most S3 returns

	var entries []Entry
	found := false
	for page.HasMorePages() {
		output, err := page.NextPage(ctx)
		if err != nil {
			return nil, b.listError(err)
		}
		found = found || len(output.Contents) > 0 || len(output.CommonPrefixes) > 0
		entries = append(entries, listEntries(dir, output)...)
	}
	if !found {
		return nil, &fs.PathError{Op: "list", Path: prefix, Err: ErrNotExist}
	}
	return entries, nil
}

// Walk runs ListObjectsV2 without delimiter, page after page, and calls fn with each key
// relative to the backend root. A prefix with no object under it is an error wrapping ErrNotExist.
func (b *S3Backend) Walk(ctx context.Context, prefix string, fn func(key string, e Entry) error) error {
	page := s3.NewListObjectsV2Paginator(b.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(b.cfg.Bucket),
		Prefix: aws.String(b.cfg.dirKey(prefix)),
	}) // pages of 1000, the most S3 returns

	found := false
	for page.HasMorePages() {
		output, err := page.NextPage(ctx)
		if err != nil {
			return b.listError(err)
		}
		for _, object := range output.Contents {
			found = true
			key := aws.ToString(object.Key)
			if strings.HasSuffix(key, "/") {
				continue // directory marker
			}
			relativeKey := b.cfg.relKey(key)
			entry := Entry{
				Name:    path.Base(relativeKey),
				IsDir:   false,
				Size:    aws.ToInt64(object.Size),
				ModTime: aws.ToTime(object.LastModified),
			}
			if err := fn(relativeKey, entry); err != nil {
				return err
			}
		}
	}
	if !found {
		return &fs.PathError{Op: "walk", Path: prefix, Err: ErrNotExist}
	}
	return nil
}

// listError logs a missing bucket, the likely misconfiguration behind a failed listing.
func (b *S3Backend) listError(err error) error {
	if _, ok := errors.AsType[*types.NoSuchBucket](err); ok {
		slog.Error("bucket does not exist", "bucket", b.cfg.Bucket, "error", err)
	}
	return err
}

// Put sends an object of known size up to partSize with one PutObject, with opts.Sha256 as its
// checksum, and a larger or unknown-size one as a multipart upload (whose checksum is
// composite: Stat then gives no Sha256).
func (b *S3Backend) Put(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) error {
	if size >= 0 && size <= partSize {
		slog.DebugContext(ctx, "s3 put", "key", key, "size", size, "method", "PutObject")
		return b.putObject(ctx, r, key, size, opts.Sha256, false)
	}
	if ra, ok := r.(io.ReaderAt); ok && size > 0 {
		slog.DebugContext(ctx, "s3 put", "key", key, "size", size, "method", "multipart",
			"parts", (size+partSize-1)/partSize, "concurrency", partConcurrency)
		return b.putPartsAt(ctx, key, ra, size, opts.Sha256)
	}
	slog.DebugContext(ctx, "s3 put", "key", key, "size", size, "method", "multipart (stream)")
	return b.putParts(ctx, key, r, opts.Sha256)
}

// putPartsAt uploads the size bytes of r, a file, as a multipart upload of partSize parts sent
// partConcurrency at a time; each part is read from r where it lies, with no buffer. A hex
// sha256, when given, is kept in the metadata of the object (see shaMetadata).
func (b *S3Backend) putPartsAt(ctx context.Context, key string, r io.ReaderAt, size int64, sha256Hex string) error {
	up, err := b.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket:   aws.String(b.cfg.Bucket),
		Key:      b.cfg.fullKey(key),
		Metadata: shaMetadata(sha256Hex),
	})
	if err != nil {
		return b.putError(err, key, false)
	}
	count := int((size + partSize - 1) / partSize)
	parts, err := runParts(ctx, count, func(ctx context.Context, i int) (*string, error) {
		start := int64(i) * partSize
		n := min(partSize, size-start)
		began := time.Now()
		defer func() { debugPart(ctx, "upload", key, i+1, count, n, began) }()
		out, err := b.client.UploadPart(ctx, &s3.UploadPartInput{
			Bucket:        aws.String(b.cfg.Bucket),
			Key:           b.cfg.fullKey(key),
			UploadId:      up.UploadId,
			PartNumber:    aws.Int32(int32(i + 1)),
			Body:          io.NewSectionReader(r, start, n),
			ContentLength: aws.Int64(n),
		})
		if err != nil {
			return nil, err
		}
		return out.ETag, nil
	})
	if err != nil {
		b.abort(ctx, key, up.UploadId)
		return b.putError(err, key, false)
	}
	return b.complete(ctx, key, up.UploadId, parts)
}

// partConcurrency is how many parts of one multipart upload or copy are sent at once.
const partConcurrency = 4

// runParts runs send for parts 0 to count-1, partConcurrency at a time, and returns them in
// order as completed parts (numbered from 1). On the first error the others are canceled.
func runParts(ctx context.Context, count int, send func(ctx context.Context, i int) (*string, error)) ([]types.CompletedPart, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	parts := make([]types.CompletedPart, count)
	var (
		wg       sync.WaitGroup
		once     sync.Once
		firstErr error
		slots    = make(chan struct{}, partConcurrency)
	)
	for i := range count {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			etag, err := send(ctx, i)
			if err != nil {
				once.Do(func() { firstErr = err; cancel() })
				return
			}
			parts[i] = types.CompletedPart{ETag: etag, PartNumber: aws.Int32(int32(i + 1))}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return parts, nil
}

// PutIfAbsent runs PutObject with If-None-Match: *; a 412 or 409 answer becomes ErrExists.
// A body of unknown size is read in memory first: PutIfAbsent writes small commit files.
func (b *S3Backend) PutIfAbsent(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) error {
	if size < 0 {
		data, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		r, size = bytes.NewReader(data), int64(len(data))
	}
	return b.putObject(ctx, r, key, size, opts.Sha256, true)
}

// putParts reads r part after part. A body that fits in one part is sent with one PutObject;
// otherwise each part is uploaded, and the upload is aborted on any failure. A hex sha256, when
// given, is kept in the metadata of the object (see shaMetadata).
func (b *S3Backend) putParts(ctx context.Context, key string, r io.Reader, sha256Hex string) error {
	buf := make([]byte, partSize)
	n, readErr := io.ReadFull(r, buf)
	if errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
		return b.putObject(ctx, bytes.NewReader(buf[:n]), key, int64(n), sha256Hex, false)
	}
	if readErr != nil {
		return readErr
	}
	up, err := b.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket:   aws.String(b.cfg.Bucket),
		Key:      b.cfg.fullKey(key),
		Metadata: shaMetadata(sha256Hex),
	})
	if err != nil {
		return b.putError(err, key, false)
	}
	var parts []types.CompletedPart
	for {
		num := aws.Int32(int32(len(parts) + 1))
		began := time.Now()
		out, err := b.client.UploadPart(ctx, &s3.UploadPartInput{
			Bucket:        aws.String(b.cfg.Bucket),
			Key:           b.cfg.fullKey(key),
			UploadId:      up.UploadId,
			PartNumber:    num,
			Body:          bytes.NewReader(buf[:n]),
			ContentLength: aws.Int64(int64(n)),
		})
		if err != nil {
			b.abort(ctx, key, up.UploadId)
			return b.putError(err, key, false)
		}
		debugPart(ctx, "upload", key, int(*num), 0, int64(n), began)
		parts = append(parts, types.CompletedPart{ETag: out.ETag, PartNumber: num})
		if errors.Is(readErr, io.ErrUnexpectedEOF) {
			break // that was the short last part
		}
		n, readErr = io.ReadFull(r, buf)
		if errors.Is(readErr, io.EOF) {
			break // nothing left
		}
		if readErr != nil && !errors.Is(readErr, io.ErrUnexpectedEOF) {
			b.abort(ctx, key, up.UploadId)
			return readErr
		}
	}
	return b.complete(ctx, key, up.UploadId, parts)
}

// Copy runs CopyObject, or a multipart copy (UploadPartCopy) beyond multipartCopyThreshold.
// Both keep the SHA-256 of src: CopyObject copies its metadata and asks S3 for the SHA-256 of
// the copy, a multipart copy writes it in the metadata of dst.
func (b *S3Backend) Copy(ctx context.Context, srcKey, dstKey string) error {
	info, err := b.Stat(ctx, srcKey)
	if err != nil {
		return err
	}
	return b.CopySized(ctx, srcKey, dstKey, info)
}

// CopySized is Copy of an object whose Info is known (its size; its SHA-256 when known),
// without its Stat.
func (b *S3Backend) CopySized(ctx context.Context, srcKey, dstKey string, known Info) error {
	if known.Size > multipartCopyThreshold {
		return b.copyParts(ctx, srcKey, dstKey, known)
	}
	_, err := b.client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket:            aws.String(b.cfg.Bucket),
		CopySource:        aws.String(b.copySource(srcKey)),
		Key:               b.cfg.fullKey(dstKey),
		ChecksumAlgorithm: types.ChecksumAlgorithmSha256,
	})
	if err != nil {
		if _, ok := errors.AsType[*types.ObjectNotInActiveTierError](err); ok {
			return fmt.Errorf("couldn't copy object %s from %s because the object isn't in the active tier: %w",
				aws.ToString(b.cfg.fullKey(dstKey)),
				aws.ToString(b.cfg.fullKey(srcKey)),
				err,
			)
		}
		return fmt.Errorf("s3: copy %s to %s: %w", srcKey, dstKey, err)
	}
	return nil
}

// copyParts copies src, known.Size bytes, to dst as a multipart copy of copyPartSize parts,
// sent partConcurrency at a time. CreateMultipartUpload does not copy the metadata of src: the
// SHA-256 is written in the metadata of dst, read from src first when known lacks it.
func (b *S3Backend) copyParts(ctx context.Context, src, dst string, known Info) error {
	if known.Sha256 == "" {
		info, err := b.Stat(ctx, src)
		if err != nil {
			return err
		}
		known.Sha256 = info.Sha256
	}
	size := known.Size
	up, err := b.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket:   aws.String(b.cfg.Bucket),
		Key:      b.cfg.fullKey(dst),
		Metadata: shaMetadata(known.Sha256),
	})
	if err != nil {
		return fmt.Errorf("s3: copy %s to %s: %w", src, dst, err)
	}
	count := int((size + copyPartSize - 1) / copyPartSize)
	slog.DebugContext(ctx, "s3 copy", "src", src, "dst", dst, "size", size, "method", "multipart",
		"parts", count, "concurrency", partConcurrency)
	parts, err := runParts(ctx, count, func(ctx context.Context, i int) (*string, error) {
		start := int64(i) * copyPartSize
		began := time.Now()
		defer func() { debugPart(ctx, "copy", dst, i+1, count, min(copyPartSize, size-start), began) }()
		out, err := b.client.UploadPartCopy(ctx, &s3.UploadPartCopyInput{
			Bucket:          aws.String(b.cfg.Bucket),
			Key:             b.cfg.fullKey(dst),
			UploadId:        up.UploadId,
			PartNumber:      aws.Int32(int32(i + 1)),
			CopySource:      aws.String(b.copySource(src)),
			CopySourceRange: aws.String(fmt.Sprintf("bytes=%d-%d", start, min(start+copyPartSize, size)-1)),
		})
		if err != nil {
			return nil, err
		}
		return out.CopyPartResult.ETag, nil
	})
	if err != nil {
		b.abort(ctx, dst, up.UploadId)
		return fmt.Errorf("s3: copy %s to %s: %w", src, dst, err)
	}
	return b.complete(ctx, dst, up.UploadId, parts)
}

// copySource is the CopySource of key: "<bucket>/<full key>", URL-encoded.
func (b *S3Backend) copySource(key string) string {
	segments := strings.Split(b.cfg.Bucket+"/"+aws.ToString(b.cfg.fullKey(key)), "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return strings.Join(segments, "/")
}

// complete completes a multipart upload of key, or aborts it when that fails.
func (b *S3Backend) complete(ctx context.Context, key string, uploadID *string, parts []types.CompletedPart) error {
	_, err := b.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket:          aws.String(b.cfg.Bucket),
		Key:             b.cfg.fullKey(key),
		UploadId:        uploadID,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	if err != nil {
		b.abort(ctx, key, uploadID)
		return b.putError(err, key, false)
	}
	return nil
}

// abort aborts a multipart upload of key, even once ctx is canceled, so its parts are not
// kept (and billed); a failure is only logged.
func (b *S3Backend) abort(ctx context.Context, key string, uploadID *string) {
	_, err := b.client.AbortMultipartUpload(context.WithoutCancel(ctx), &s3.AbortMultipartUploadInput{
		Bucket:   aws.String(b.cfg.Bucket),
		Key:      b.cfg.fullKey(key),
		UploadId: uploadID,
	})
	if err != nil {
		slog.Warn("s3: aborting a multipart upload failed", "key", key, "error", err)
		return
	}
	slog.DebugContext(ctx, "s3 multipart aborted", "key", key)
}

// debugPart writes, at the debug level, that part number of count (0: unknown) of key, size
// bytes, ended; began is when it was sent.
func debugPart(ctx context.Context, op, key string, number, count int, size int64, began time.Time) {
	part := strconv.Itoa(number)
	if count > 0 {
		part += "/" + strconv.Itoa(count)
	}
	slog.DebugContext(ctx, "s3 part", "op", op, "key", key, "part", part, "size", size, "duration", time.Since(began))
}

// Delete runs DeleteObject; a missing key is not an error.
func (b *S3Backend) Delete(ctx context.Context, key string) error {
	_, err := b.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(b.cfg.Bucket),
		Key:    b.cfg.fullKey(key),
	})
	if err != nil && !notFound(err) { // S3 answers 204 for a missing key; some compatible stores 404
		return fmt.Errorf("s3: delete %s in bucket %s: %w", key, b.cfg.Bucket, err)
	}
	return nil
}

// DeletePrefix lists the keys under prefix and deletes them by batches of 1000 (one page each).
func (b *S3Backend) DeletePrefix(ctx context.Context, prefix string) error {
	if strings.Trim(prefix, "/") == "" {
		return errors.New("s3: refusing to delete the whole bucket")
	}
	paginator := s3.NewListObjectsV2Paginator(b.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(b.cfg.Bucket),
		Prefix: aws.String(b.cfg.dirKey(prefix)),
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return b.listError(err)
		}
		if len(page.Contents) == 0 {
			continue
		}
		objects := make([]types.ObjectIdentifier, 0, len(page.Contents))
		for _, object := range page.Contents {
			objects = append(objects, types.ObjectIdentifier{
				Key: object.Key,
			})
		}

		result, err := b.client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
			Bucket: aws.String(b.cfg.Bucket),
			Delete: &types.Delete{Objects: objects},
		})
		if err != nil {
			return fmt.Errorf("delete S3 objects: %w", err)
		}
		if len(result.Errors) > 0 {
			return fmt.Errorf("failed to delete %d S3 objects: key=%s code=%s message=%s",
				len(result.Errors),
				aws.ToString(result.Errors[0].Key),
				aws.ToString(result.Errors[0].Code),
				aws.ToString(result.Errors[0].Message),
			)
		}
	}
	return nil
}

// newPresignClient signs the URLs of cfg's bucket: with the endpoint and path style of the
// client, or cfg.PublicEndpoint when set.
func newPresignClient(client *s3.Client, cfg S3Config) *s3.PresignClient {
	return s3.NewPresignClient(client, func(o *s3.PresignOptions) {
		if cfg.PublicEndpoint != "" {
			o.ClientOptions = append(o.ClientOptions, func(opts *s3.Options) {
				opts.BaseEndpoint = aws.String(cfg.PublicEndpoint)
			})
		}
	})
}

// SignedURL presigns a GetObject of key valid for ttl, between MinSignedURLTTL and
// MaxSignedURLTTL. The object is downloaded as an attachment named filename. Signing is local:
// it makes no request, and does not check that key exists.
func (b *S3Backend) SignedURL(ctx context.Context, key, filename string, ttl time.Duration) (string, error) {
	if ttl < MinSignedURLTTL || ttl > MaxSignedURLTTL {
		return "", fmt.Errorf("s3: signed URL ttl %s is not between %s and %s", ttl, MinSignedURLTTL, MaxSignedURLTTL)
	}
	req, err := b.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket:                     aws.String(b.cfg.Bucket),
		Key:                        b.cfg.fullKey(key),
		ResponseContentDisposition: aws.String(mime.FormatMediaType("attachment", map[string]string{"filename": filename})),
		ResponseContentType:        aws.String("application/octet-stream"),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("s3: signing %s: %w", key, err)
	}
	return req.URL, nil
}

// Caps reports no free-space notion, no atomic rename, and signed URLs.
func (b *S3Backend) Caps() Capabilities {
	return Capabilities{
		SignedURL:    true,
		FreeSpace:    false,
		AtomicRename: false,
	}
}

type lazyObject struct {
	b    *S3Backend
	ctx  context.Context
	key  string
	size int64
	info Info
	pos  int64
	body io.ReadCloser
}

// Info is what the HeadObject of Open returned: size, modification time, ETag, SHA-256.
func (o *lazyObject) Info() Info { return o.info }

func (o *lazyObject) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = o.pos + offset
	case io.SeekEnd:
		next = o.size + offset
	default:
		return 0, fmt.Errorf("s3: invalid whence %d", whence)
	}

	if next < 0 {
		return 0, fmt.Errorf("s3: negative position")
	}

	if o.body != nil {
		_ = o.body.Close()
		o.body = nil
	}
	o.pos = next
	return next, nil
}

func (o *lazyObject) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if o.pos >= o.size {
		return 0, io.EOF
	}

	if o.body == nil {
		out, err := o.b.client.GetObject(o.ctx, &s3.GetObjectInput{
			Bucket: aws.String(o.b.cfg.Bucket),
			Key:    o.b.cfg.fullKey(o.key),
			Range:  aws.String(fmt.Sprintf("bytes=%d-", o.pos)),
		})
		if err != nil {
			return 0, err
		}
		o.body = out.Body
	}
	n, err := o.body.Read(p)
	o.pos += int64(n)
	if err != nil {
		_ = o.body.Close()
		o.body = nil
		if err == io.EOF && n > 0 {
			err = nil
		}
	}

	if o.body != nil && o.pos >= o.size {
		_ = o.body.Close()
		o.body = nil
	}

	return n, err
}

func (o *lazyObject) Close() error {
	if o.body == nil {
		return nil
	}
	err := o.body.Close()
	o.body = nil
	return err
}

// putObject writes the size bytes of r to key with one PutObject; with ifAbsent, only if key
// does not exist yet, else ErrExists. A hex sha256, when given, is sent as ChecksumSHA256: S3
// refuses a body that does not match it, and Stat reads it back, so publishing need not
// download the object to hash it.
func (b *S3Backend) putObject(ctx context.Context, r io.Reader, key string, size int64, sha256Hex string, ifAbsent bool) error {
	input := &s3.PutObjectInput{
		Bucket:        aws.String(b.cfg.Bucket),
		Key:           b.cfg.fullKey(key),
		Body:          r,
		ContentLength: aws.Int64(size),
	}
	if sum := base64Checksum(sha256Hex); sum != "" {
		input.ChecksumSHA256 = aws.String(sum)
		input.Metadata = shaMetadata(sha256Hex)
	}

	if ifAbsent {
		input.IfNoneMatch = aws.String("*")
	}

	if _, err := b.client.PutObject(ctx, input); err != nil {
		return b.putError(err, key, ifAbsent)
	}
	return nil
}

// putError maps a failed PutObject. With If-None-Match, 412 PreconditionFailed (key exists)
// and 409 ConditionalRequestConflict (a concurrent write of key) are ErrExists.
func (b *S3Backend) putError(err error, key string, ifAbsent bool) error {
	if apiErr, ok := errors.AsType[smithy.APIError](err); ok {
		switch apiErr.ErrorCode() {
		case "PreconditionFailed", "ConditionalRequestConflict":
			if ifAbsent {
				return ErrExists
			}
		case "EntityTooLarge":
			return fmt.Errorf("s3: object %s is too large for bucket %s: %w", key, b.cfg.Bucket, err)
		}
	}
	return fmt.Errorf("couldn't upload file %v to %v: %w", key, b.cfg.Bucket, err)
}

var (
	_ AbstractBackend = (*S3Backend)(nil)
	_ Signer          = (*S3Backend)(nil)
	_ Described       = (*lazyObject)(nil)
	_ SizedCopier     = (*S3Backend)(nil)
)
