package storage

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

type S3Config struct {
	Bucket              string
	Prefix              string
	Region              string
	Endpoint            string // empty: AWS; otherwise MinIO, OVHcloud, DigitalOcean Spaces...
	PathStyle           bool   // true for MinIO and some compatible stores
	CheckWrite          bool   // also check write access at startup
	sharedConfigProfile string
}

type S3Backend struct {
	client     *s3.Client
	uploader   any
	downloader any
	cfg        S3Config
}

func (c S3Config) clearPrefix() string {
	if c.Prefix != "" {
		return strings.Trim(c.Prefix, "/")
	}
	return c.Prefix
}

// fullKey combine prefix+key
func (c S3Config) fullKey(key string) *string {
	return aws.String(path.Join(c.clearPrefix(), key))
}

func (b *S3Backend) PutFile(ctx context.Context, key, localPath string, opts PutOptions) error {
	panic("implement me")
}

func NewAmazonS3(cfg S3Config) (*S3Backend, error) {
	ctx := context.Background()
	httpClient := http.DefaultClient
	if os.Getenv("AWS_INSECURE_SKIP_VERIFY") == "true" {
		httpClient = &http.Client{Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		}}
	}

	var opts []func(*config.LoadOptions) error
	opts = append(opts, config.WithRegion(cfg.Region), config.WithHTTPClient(httpClient))
	if cfg.sharedConfigProfile != "" {
		opts = append(opts, config.WithSharedConfigProfile(cfg.sharedConfigProfile))
	}

	sdkConfig, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("couldn't load default configuration. Have you set up your AWS account %s", "?")
	}

	svc := s3.NewFromConfig(sdkConfig, func(options *s3.Options) {
		if cfg.Endpoint != "" {
			options.BaseEndpoint = aws.String(cfg.Endpoint)
		}
		options.UsePathStyle = cfg.PathStyle
	})

	backend := &S3Backend{
		client:     svc,
		uploader:   transfermanager.New(svc),
		downloader: nil,
		cfg:        cfg,
	}

	if cfg.CheckWrite {
		key := "bin.local/.uploads-tmp/.check-" + rand.Text()
		if err := backend.Put(ctx, key, strings.NewReader("ok"), 2, PutOptions{}); err != nil {
			return nil, fmt.Errorf("s3: bucket %s is not writable: %w", cfg.Bucket, err)
		}
		if err := backend.Delete(ctx, key); err != nil {
			return nil, fmt.Errorf("s3: bucket %s refuses deletes: %w", cfg.Bucket, err)
		}
	}
	return backend, nil
}

// Stat runs HeadObject with ChecksumMode enabled; Sha256 is set only for single-part objects.
func (b *S3Backend) Stat(ctx context.Context, key string) (Info, error) {
	output, err := b.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket:       aws.String(b.cfg.Bucket),
		Key:          b.cfg.fullKey(key),
		ChecksumMode: types.ChecksumModeEnabled,
	})
	if err != nil {
		if apiError, ok := errors.AsType[smithy.APIError](err); ok {
			var notFound *types.NotFound
			switch {
			case errors.As(apiError, &notFound):
				return Info{}, ErrNotExist
			default:
				return Info{}, fmt.Errorf("either you don't have access to bucket %v or another error occurred. Here is what happened: %v", b.cfg.Bucket, err)
			}
		}
		return Info{}, err
	}
	return Info{
		Sha256:  aws.ToString(output.ChecksumSHA256),
		Size:    aws.ToInt64(output.ContentLength),
		ModTime: aws.ToTime(output.LastModified),
		ETag:    aws.ToString(output.ETag),
	}, err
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
	}, nil
}

// Get downloads the whole object with GetObject.
func (b *S3Backend) Get(ctx context.Context, key string) ([]byte, error) {
	r, err := b.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	res, err := b.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(b.cfg.Bucket),
		Key:    b.cfg.fullKey(key),
	})
	if err != nil {
		if noKey, ok := errors.AsType[*types.NoSuchKey](err); ok {
			err = noKey
		}
		return nil, err
	}
	defer res.Body.Close()
	return io.ReadAll(res.Body)
}

// List runs ListObjectsV2 with the "/" delimiter: common prefixes are directories.
func (b *S3Backend) List(ctx context.Context, prefix string) ([]Entry, error) {
	// r, err := b.Open(ctx, prefix)
	var err error
	var output *s3.ListObjectsV2Output
	input := &s3.ListObjectsV2Input{
		Bucket:    aws.String(b.cfg.Bucket),
		Prefix:    aws.String(prefix),
		Delimiter: aws.String("/"),
	}

	page := s3.NewListObjectsV2Paginator(b.client, input, func(options *s3.ListObjectsV2PaginatorOptions) {
		options.Limit = 50
	})

	var entries []Entry

	for page.HasMorePages() {
		output, err = page.NextPage(ctx)
		if err != nil {
			var noBucket *types.NoSuchBucket
			if errors.As(err, &noBucket) {
				slog.Error("bucket does not exist", "bucket", b.cfg.Bucket, "error", err)
				err = noBucket
			}
			break
		} else {
			for _, commonPrefix := range output.CommonPrefixes {
				entries = append(entries, Entry{
					Name:  aws.ToString(commonPrefix.Prefix),
					IsDir: true,
				})
			}
			for _, object := range output.Contents {
				entries = append(entries, Entry{
					Name:    aws.ToString(object.Key),
					IsDir:   false,
					Size:    aws.ToInt64(object.Size),
					ModTime: aws.ToTime(object.LastModified),
				})
			}
		}
	}
	return entries, err
}

// Walk runs ListObjectsV2 without delimiter, page after page.
func (b *S3Backend) Walk(ctx context.Context, prefix string, fn func(key string, e Entry) error) error {
	var err error
	var output *s3.ListObjectsV2Output
	input := &s3.ListObjectsV2Input{
		Bucket: aws.String(b.cfg.Bucket),
		Prefix: aws.String(prefix),
	}
	page := s3.NewListObjectsV2Paginator(b.client, input, func(options *s3.ListObjectsV2PaginatorOptions) {
		options.Limit = 50
	})

	for page.HasMorePages() {
		output, err = page.NextPage(ctx)
		if err != nil {
			var noBucket *types.NoSuchBucket
			if errors.As(err, &noBucket) {
				slog.Error("bucket does not exist", "bucket", b.cfg.Bucket, "error", err)
				err = noBucket
			}
			break
		} else {
			for _, object := range output.Contents {
				key := aws.ToString(object.Key)
				if strings.HasSuffix(key, "/") {
					continue
				}
				relativeKey := strings.TrimPrefix(key, aws.ToString(b.cfg.fullKey(key)))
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
	}
	return err
}

// Put uploads through the multipart manager with a SHA-256 checksum computed by S3.
func (b *S3Backend) Put(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) error {
	_, err := b.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(b.cfg.Bucket),
		Key:    aws.String(key),
		Body:   r,
	})
	if err != nil {
		var apiErr smithy.APIError
		if errors.As(err, &apiErr) && apiErr.ErrorCode() == "EntityTooLarge" {
			return fmt.Errorf("Error while uploading object to %s. The object is too large.\n", b.cfg.Bucket)
		}
		return fmt.Errorf("couldn't upload file %v to %v:%v. Here's why: %v", key, b.cfg.Bucket, key, err)
	}

	err = s3.NewObjectExistsWaiter(b.client).Wait(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(b.cfg.Bucket),
		Key:    aws.String(key),
	}, time.Minute)
	if err != nil {
		return fmt.Errorf("failed attempt to wait for object %s to exit", key)
	}
	return nil
}

// PutIfAbsent runs PutObject with If-None-Match: *; a 412 answer becomes ErrExists.
func (b *S3Backend) PutIfAbsent(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) error {
	return b.putObject(ctx, r, key, true)
}

// Copy runs CopyObject, or UploadPartCopy beyond 5 GiB.
func (b *S3Backend) Copy(ctx context.Context, srcKey, dstKey string) error {
	// f, err := b.Open(ctx, srcKey)
	info, err := b.Stat(ctx, srcKey)
	if err != nil {
		return err
	}
	sizeGiB := info.Size / (1 << 30)
	if sizeGiB > 5 {
		panic("Large file copy it not implemented")
	}
	fmt.Println("+++++++++++++++++++++++++++++++++++++++++++++++++++++")
	fmt.Println(b.cfg.Bucket)
	fmt.Println(srcKey)
	fmt.Println(dstKey)
	fmt.Println("+++++++++++++++++++++++++++++++++++++++++++++++++++++")
	_, err = b.client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket:     aws.String(b.cfg.Bucket),
		CopySource: aws.String(fmt.Sprintf("%v/%v", b.cfg.Bucket, aws.ToString(b.cfg.fullKey(srcKey)))),
		Key:        b.cfg.fullKey(dstKey),
	})

	if err != nil {
		if _, ok := errors.AsType[*types.ObjectNotInActiveTierError](err); ok {
			return fmt.Errorf("couldn't copy object %s from %s because the object isn't in the active tier",
				aws.ToString(b.cfg.fullKey(dstKey)),
				aws.ToString(b.cfg.fullKey(srcKey)),
			)
		}
		return err
	}

	err = s3.NewObjectExistsWaiter(b.client).Wait(
		ctx,
		&s3.HeadObjectInput{
			Bucket: aws.String(b.cfg.Bucket),
			Key:    b.cfg.fullKey(dstKey),
		}, time.Minute)
	if err != nil {
		slog.WarnContext(ctx, "failed attempt to wait for object %s to exist", "key", b.cfg.fullKey(dstKey))
	}
	return err
}

// Delete runs DeleteObject.
func (b *S3Backend) Delete(ctx context.Context, key string) error {
	_, err := b.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(b.cfg.Bucket),
		Key:    b.cfg.fullKey(key),
	})
	if err != nil {
		var noBucket *types.NoSuchBucket
		if errors.Is(err, noBucket) {
			return fmt.Errorf("bucket %s doesn't not exist", b.cfg.Bucket)
		}
		var noKey *types.NoSuchKey
		if errors.Is(err, noKey) {
			return fmt.Errorf("object key %s doesn't not exist", *b.cfg.fullKey(key))
		}
		return err
	}
	return nil
}

// DeletePrefix lists the keys under prefix and deletes them by batches of 1000.
func (b *S3Backend) DeletePrefix(ctx context.Context, prefix string) error {
	paginator := s3.NewListObjectsV2Paginator(b.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(b.cfg.Bucket),
		Prefix: b.cfg.fullKey(prefix),
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			var noBucket *types.NoSuchBucket
			if errors.As(err, &noBucket) {
				slog.Error("bucket does not exist", "bucket", b.cfg.Bucket, "error", err)
				err = noBucket
			}
			break
		} else {
			if len(page.Contents) <= 0 || len(page.CommonPrefixes) <= 0 {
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
					result.Errors[0].Key,
					result.Errors[0].Code,
					result.Errors[0].Message,
				)
			}
		}
	}
	return nil
}

// SignedURL presigns a GetObject with Content-Disposition: attachment; filename=….
func (b *S3Backend) SignedURL(ctx context.Context, key, filename string, ttl time.Duration) (string, error) {
	panic("TODO")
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
	pos  int64
	body io.ReadCloser
}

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

func (b *S3Backend) putObject(ctx context.Context, r io.Reader, key string, ifExists bool) error {
	input := &s3.PutObjectInput{
		Bucket: aws.String(b.cfg.Bucket),
		Key:    aws.String(key),
		Body:   r,
	}

	if ifExists {
		input.IfNoneMatch = aws.String("*")
	}

	_, err := b.client.PutObject(ctx, input)
	if err != nil {
		var apiErr smithy.APIError
		if errors.As(err, &apiErr) {
			switch apiErr.ErrorCode() {
			case "EntityTooLarge":
				err = fmt.Errorf("Error while uploading object to %s. The object is too large.\n", b.cfg.Bucket)
			case "PreconditionFailed":
			case "ConditionalRequestConflict":
				if ifExists {
					slog.WarnContext(ctx, "The file already exists", "warning", ErrExists)
					return nil
				}
				err = ErrExists
			}
			return err
		}
		return fmt.Errorf("couldn't upload file %v to %v:%v. Here's why: %v", key, b.cfg.Bucket, key, err)
	}

	err = s3.NewObjectExistsWaiter(b.client).Wait(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(b.cfg.Bucket),
		Key:    aws.String(key),
	}, time.Minute)
	if err != nil {
		return fmt.Errorf("failed attempt to wait for object %s to exit", key)
	}
	return nil
}
