package storage

import (
	"context"
	"io"
	"time"
)

type (
	Info struct {
		Size    int64
		ModTime time.Time
		ETag    string
		Sha256  string
	}

	Object interface {
		io.ReadSeekCloser
	}

	Entry struct {
		Name    string
		IsDir   bool
		Size    bool
		ModTime time.Time
	}

	PutOptions struct {
		ContentType string
		Sha256      string
	}

	Capabilities struct {
		FreeSpace, SignedURL, AtomicRename bool
	}
)

type AbstractBackend interface {
	// Stat returns the metadata of key, or an error wrapping ErrNotExist.
	Stat(ctx context.Context, key string) (Info, error)
	// Open returns a seekable reader on key
	Open(ctx context.Context, key string) (Object, error)
	// Get returns the whole content of key
	Get(ctx context.Context, key string) ([]byte, error)
	// List returns the direct children of prefix, files and subdirectories
	List(ctx context.Context, prefix string) ([]Entry, error)
	// Walk calls fn for every file under prefix, recursively
	Walk(ctx context.Context, prefix string, fn func(key string, e Entry) error) error

	// Put replaces key atomically with the size bytes read from reader
	Put(ctx context.Context, key string, reader io.Reader, size int64, opts PutOptions) error
	// PutIfAbsent writes key only if it doesn't exist yet, else returns ErrExists.
	PutIfAbsent(ctx context.Context, key string, reader io.Reader, size int64, opts PutOptions) error
	// Copy duplicate src to dst inside backend, replacing dst.
	Copy(ctx context.Context, src, dst string) error
	// Delete removes key; a missing key is an error
	Delete(ctx context.Context, key string) error
	// DeletePrefix removes every key under prefix
	DeletePrefix(ctx context.Context, prefix string) error

	// Caps tells what the backend supports natively
	Caps() Capabilities
}

type Renamer interface {
	// Rename moves src to dst in one atomic step (a whole directory on disk)
	Rename(ctx context.Context, src, dst string) error
}

type Signer interface {
	// SignedURL returns a temporary GET URL for key, downloaded under filename.
	SignedURL(ctx context.Context, key, filename string, ttl time.Duration) (string, error)
}

// Promote moves the files of a staged version from fromPrefix to toPrefix and writes commit last,
// with PutIfAbsent, so the version becomes visible in one step. It renames when from and to are
// the same Renamer, copies inside one backend, and streams from one backed to the other otherwise.
func Promote(from AbstractBackend, fromPrefix string, to AbstractBackend, toPrefix string, files []string, commit string) error {
	panic("TODO")
}
