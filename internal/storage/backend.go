package storage

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"time"
)

var (
	ErrNotExist = fs.ErrNotExist
	ErrExists   = errors.New("storage: key already exists")
)

// Keys are slash-separated paths relative to the backend root ("bin.local/assets/binaries/p/v/f"),
// valid for fs.ValidPath. A "directory" is only a key prefix: object stores have none, so the
// contract below never relies on one existing on its own.
type (
	// Info describes one object (a file); directories have no Info.
	Info struct {
		Size    int64
		ModTime time.Time
		ETag    string
		Sha256  string
	}

	Object interface {
		io.ReadSeekCloser
	}

	// Entry is one child listed by List, or one object walked by Walk (IsDir is then false).
	Entry struct {
		Name    string
		IsDir   bool
		Size    int64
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
	// Stat returns the metadata of the object key; a missing key, or a directory, is an
	// error wrapping ErrNotExist.
	Stat(ctx context.Context, key string) (Info, error)
	// Open returns a seekable reader on the object key; a missing key, or a directory, is an
	// error wrapping ErrNotExist.
	Open(ctx context.Context, key string) (Object, error)
	// Get returns the whole content of the object key.
	Get(ctx context.Context, key string) ([]byte, error)
	// List returns the direct children of prefix, objects and subdirectories; a prefix with
	// nothing under it is an error wrapping ErrNotExist.
	List(ctx context.Context, prefix string) ([]Entry, error)
	// Walk calls fn for every object under prefix, recursively, with its full key; a prefix
	// with nothing under it is an error wrapping ErrNotExist.
	Walk(ctx context.Context, prefix string, fn func(key string, e Entry) error) error

	// Put replaces key atomically with the size bytes read from reader (size -1: unknown).
	Put(ctx context.Context, key string, reader io.Reader, size int64, opts PutOptions) error
	// PutFile stores the local file at localPath under key; localPath is consumed.
	PutFile(ctx context.Context, key, localPath string, opts PutOptions) error
	// PutIfAbsent writes key only if it doesn't exist yet, else returns ErrExists.
	PutIfAbsent(ctx context.Context, key string, reader io.Reader, size int64, opts PutOptions) error
	// Copy duplicates src to dst inside the backend, replacing dst.
	Copy(ctx context.Context, src, dst string) error
	// Delete removes the object key; a missing key is not an error.
	Delete(ctx context.Context, key string) error
	// DeletePrefix removes every key under prefix; an empty prefix is refused.
	DeletePrefix(ctx context.Context, prefix string) error

	// Caps tells what the backend supports natively.
	Caps() Capabilities

	Name() string
}

// Described is an Object that carries the Info of its key, read when it was opened: serving it
// needs no extra Stat. Both backends' objects are Described.
type Described interface {
	Info() Info
}

// SizedCopier copies an object whose Info the caller already knows, saving the Stat that Copy
// needs: its size chooses between a single and a multipart copy, and its SHA-256 (when known)
// is kept on the copy.
type SizedCopier interface {
	CopySized(ctx context.Context, src, dst string, known Info) error
}

type Renamer interface {
	// Rename moves src to dst in one atomic step (a whole directory on disk).
	Rename(ctx context.Context, src, dst string) error
}

type Signer interface {
	// SignedURL returns a temporary GET URL for key, downloaded under filename.
	SignedURL(ctx context.Context, key, filename string, ttl time.Duration) (string, error)
}

// Bounds of a signed URL's validity: SigV4 accepts up to 7 days.
const (
	MinSignedURLTTL = time.Minute
	MaxSignedURLTTL = 7 * 24 * time.Hour
)

// Exists reports whether the object key exists.
func Exists(ctx context.Context, b AbstractBackend, key string) (bool, error) {
	_, err := b.Stat(ctx, key)
	if errors.Is(err, ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// DirExists reports whether prefix is a directory: on disk, that it exists, even empty;
// on an object store, that a key lives under it.
func DirExists(ctx context.Context, b AbstractBackend, prefix string) (bool, error) {
	_, err := b.List(ctx, prefix)
	if errors.Is(err, ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
