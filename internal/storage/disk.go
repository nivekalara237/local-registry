package storage

import (
	"context"
	"io"
)

type DiskBackend struct {
	// root string: the asset path, opened through os.OpenRoot at each call
}

// NewDisk returns a backend rooted at root, which must be an existing directory.
func NewDisk(root string) (*DiskBackend, error) {
	panic("TODO")
}

// Stat returns the size and modification time of key through os.Root; Sha256 is always empty.
func (b *DiskBackend) Stat(ctx context.Context, key string) (Info, error) { panic("TODO") }

// Open opens key through os.Root, so a symbolic link cannot lead outside root.
func (b *DiskBackend) Open(ctx context.Context, key string) (Object, error) { panic("TODO") }

// Get reads the whole file.
func (b *DiskBackend) Get(ctx context.Context, key string) ([]byte, error) { panic("TODO") }

// List reads the directory prefix with os.ReadDir; a missing directory is an empty list.
func (b *DiskBackend) List(ctx context.Context, prefix string) ([]Entry, error) { panic("TODO") }

// Walk calls fn for every regular file under prefix, with filepath.WalkDir.
func (b *DiskBackend) Walk(ctx context.Context, prefix string, fn func(key string, e Entry) error) error {
	panic("TODO")
}

// Put writes r to a .tmp-* file next to key, syncs it, then renames it over key
// (the former writeAtomic); parent directories are created.
func (b *DiskBackend) Put(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) error {
	panic("TODO")
}

// PutIfAbsent writes a .tmp-* file then links it to key with os.Link, which fails
// atomically when key exists: that failure becomes ErrExists.
func (b *DiskBackend) PutIfAbsent(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) error {
	panic("TODO")
}

// Copy copies src to dst atomically (the former copyAtomic).
func (b *DiskBackend) Copy(ctx context.Context, src, dst string) error { panic("TODO") }

// Delete removes key; a missing key is not an error.
func (b *DiskBackend) Delete(ctx context.Context, key string) error { panic("TODO") }

// DeletePrefix removes the directory prefix and everything under it.
func (b *DiskBackend) DeletePrefix(ctx context.Context, prefix string) error { panic("TODO") }

// Rename moves src to dst with os.Rename: a whole staged version becomes published in one step.
func (b *DiskBackend) Rename(ctx context.Context, src, dst string) error { panic("TODO") }

// Caps reports free-space checks and atomic rename, but no signed URLs.
func (b *DiskBackend) Caps() Capabilities {
	return Capabilities{FreeSpace: true, AtomicRename: true}
}

var (
	_ AbstractBackend = (*DiskBackend)(nil)
	_ Renamer         = (*DiskBackend)(nil)
)
