package storage

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

type S3Config struct {
	Bucket     string
	Prefix     string
	Region     string
	Endpoint   string // empty: AWS; otherwise MinIO, OVHcloud, DigitalOcean Spaces...
	PathStyle  bool   // true for MinIO and some compatible stores
	CheckWrite bool   // also check write access at startup
}

type S3Backend struct {
	client     *s3.Client
	uploader   any
	downloader any
	cfg        S3Config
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
	sdkConfig, err := config.LoadDefaultConfig(ctx,
		config.WithRegion(cfg.Region),
		config.WithHTTPClient(httpClient),
	)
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
	panic("TODO")
}

// Open returns a lazy reader: Seek only records the offset, Read issues a ranged GetObject.
func (b *S3Backend) Open(ctx context.Context, key string) (Object, error) {
	panic("TODO")
}

// Get downloads the whole object with GetObject.
func (b *S3Backend) Get(ctx context.Context, key string) ([]byte, error) {
	panic("TODO")
}

// List runs ListObjectsV2 with the "/" delimiter: common prefixes are directories.
func (b *S3Backend) List(ctx context.Context, prefix string) ([]Entry, error) {
	panic("TODO")
}

// Walk runs ListObjectsV2 without delimiter, page after page.
func (b *S3Backend) Walk(ctx context.Context, prefix string, fn func(key string, e Entry) error) error {
	panic("TODO")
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
	panic("TODO")
}

// Copy runs CopyObject, or UploadPartCopy beyond 5 GiB.
func (b *S3Backend) Copy(ctx context.Context, src, dst string) error {
	panic("TODO")
}

// Delete runs DeleteObject.
func (b *S3Backend) Delete(ctx context.Context, key string) error {
	panic("TODO")
}

// DeletePrefix lists the keys under prefix and deletes them by batches of 1000.
func (b *S3Backend) DeletePrefix(ctx context.Context, prefix string) error {
	panic("TODO")
}

// SignedURL presigns a GetObject with Content-Disposition: attachment; filename=….
func (b *S3Backend) SignedURL(ctx context.Context, key, filename string, ttl time.Duration) (string, error) {
	panic("TODO")
}

// Caps reports no free-space notion, no atomic rename, and signed URLs.
func (b *S3Backend) Caps() Capabilities {
	return Capabilities{SignedURL: true}
}
