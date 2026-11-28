package storage

import (
	"context"
	"io"
	"time"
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
}

func NewAmazonS3(ctx context.Context, cfg S3Backend) (*S3Backend, error) {
	panic("TODO")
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
	panic("TODO")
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
