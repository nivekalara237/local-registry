package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"syscall"
)

// rename is os.Rename; tests replace it to cross filesystems.
var rename = os.Rename

type DiskBackend struct {
	// root the asset path, opened through os.OpenRoot at each call
	root string
}

// NewDisk returns a backend rooted at root, which must be an existing directory. Every key
// is resolved through an os.Root: neither "..", nor a symbolic link, can lead outside root.
func NewDisk(root string) *DiskBackend {
	return &DiskBackend{root}
}

// name turns key into a name for os.Root: "" is the root itself.
func name(key string) (string, error) {
	if key == "" {
		return ".", nil
	}
	if !fs.ValidPath(key) {
		return "", &fs.PathError{Op: "disk", Path: key, Err: ErrNotExist}
	}
	return key, nil
}

// open opens root and validates key; the caller closes the root.
func (b *DiskBackend) open(key string) (*os.Root, string, error) {
	n, err := name(key)
	if err != nil {
		return nil, "", err
	}
	r, err := os.OpenRoot(b.root)
	if err != nil {
		return nil, "", err
	}
	return r, n, nil
}

// Stat returns the size and modification time of the regular file key; Sha256 is always empty.
func (b *DiskBackend) Stat(_ context.Context, key string) (Info, error) {
	r, n, err := b.open(key)
	if err != nil {
		return Info{}, err
	}
	defer r.Close()
	fi, err := r.Stat(n)
	if err != nil {
		return Info{}, err
	}
	if !fi.Mode().IsRegular() {
		return Info{}, &fs.PathError{Op: "stat", Path: key, Err: ErrNotExist}
	}
	return Info{Size: fi.Size(), ModTime: fi.ModTime()}, nil
}

// Open opens the regular file key; the file stays readable once the root is closed. The
// object is Described: it carries the size and modification time read at opening.
func (b *DiskBackend) Open(_ context.Context, key string) (Object, error) {
	r, n, err := b.open(key)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	f, err := r.Open(n)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		f.Close()
		return nil, &fs.PathError{Op: "open", Path: key, Err: ErrNotExist}
	}
	return &diskObject{File: f, info: Info{Size: fi.Size(), ModTime: fi.ModTime()}}, nil
}

// diskObject is an open file and the Info it had when opened.
type diskObject struct {
	*os.File
	info Info
}

// Info is the size and modification time of the file when it was opened.
func (o *diskObject) Info() Info { return o.info }

// Get reads the whole regular file key.
func (b *DiskBackend) Get(ctx context.Context, key string) ([]byte, error) {
	f, err := b.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// List reads the directory prefix; symbolic links and other non-regular files are left out.
// A missing prefix, or one that is not a directory, is an error wrapping ErrNotExist.
func (b *DiskBackend) List(_ context.Context, prefix string) ([]Entry, error) {
	r, n, err := b.open(prefix)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if fi, err := r.Stat(n); err != nil {
		return nil, err
	} else if !fi.IsDir() {
		return nil, &fs.PathError{Op: "list", Path: prefix, Err: ErrNotExist}
	}
	entries, err := fs.ReadDir(r.FS(), n)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue // removed meanwhile
		}
		out = append(out, Entry{Name: e.Name(), IsDir: e.IsDir(), Size: info.Size(), ModTime: info.ModTime()})
	}
	return out, nil
}

func (b *DiskBackend) Name() string {
	return "disk"
}

// Walk calls fn for every regular file under prefix, in lexical order, with its key.
func (b *DiskBackend) Walk(_ context.Context, prefix string, fn func(key string, e Entry) error) error {
	r, n, err := b.open(prefix)
	if err != nil {
		return err
	}
	defer r.Close()
	return fs.WalkDir(r.FS(), n, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return fn(p, Entry{Name: d.Name(), Size: info.Size(), ModTime: info.ModTime()})
	})
}

// Put writes reader to a .tmp-* file next to key, then renames it over key, so readers never
// see half a file; parent directories are created.
func (b *DiskBackend) Put(_ context.Context, key string, reader io.Reader, size int64, _ PutOptions) error {
	r, n, err := b.open(key)
	if err != nil {
		return err
	}
	defer r.Close()
	tmp, err := writeTemp(r, n, reader, size)
	if err != nil {
		return err
	}
	defer func() { _ = r.Remove(tmp) }() // no-op once renamed
	return r.Rename(tmp, n)
}

// PutFile moves localPath to key with a rename, or copies it when localPath is on another
// filesystem; localPath is removed either way.
func (b *DiskBackend) PutFile(ctx context.Context, key, localPath string, opts PutOptions) error {
	r, n, err := b.open(key)
	if err != nil {
		return err
	}
	defer r.Close()
	if n == "." {
		return &fs.PathError{Op: "put", Path: key, Err: fs.ErrInvalid}
	}
	if err := r.MkdirAll(path.Dir(n), 0o755); err != nil {
		return err
	}
	err = rename(localPath, filepath.Join(b.root, filepath.FromSlash(n)))
	if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := b.Put(ctx, key, f, -1, opts); err != nil {
		return err
	}
	return os.Remove(localPath)
}

// PutIfAbsent writes key only when it does not exist: the .tmp-* file is hard-linked to key,
// which fails atomically when key exists; that failure becomes ErrExists.
func (b *DiskBackend) PutIfAbsent(_ context.Context, key string, reader io.Reader, size int64, _ PutOptions) error {
	r, n, err := b.open(key)
	if err != nil {
		return err
	}
	defer r.Close()
	tmp, err := writeTemp(r, n, reader, size)
	if err != nil {
		return err
	}
	defer func() { _ = r.Remove(tmp) }()
	if err := r.Link(tmp, n); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return ErrExists
		}
		return err
	}
	return nil
}

// Copy streams src into dst, which is replaced atomically.
func (b *DiskBackend) Copy(ctx context.Context, src, dst string) error {
	f, err := b.Open(ctx, src)
	if err != nil {
		return err
	}
	defer f.Close()
	return b.Put(ctx, dst, f, -1, PutOptions{})
}

// Delete removes the file key; a missing key is not an error.
func (b *DiskBackend) Delete(_ context.Context, key string) error {
	r, n, err := b.open(key)
	if err != nil {
		return err
	}
	defer r.Close()
	if err := r.Remove(n); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// DeletePrefix removes the directory prefix and everything under it.
func (b *DiskBackend) DeletePrefix(_ context.Context, prefix string) error {
	if prefix == "" {
		return errors.New("disk: refusing to delete the whole asset path")
	}
	r, n, err := b.open(prefix)
	if err != nil {
		return err
	}
	defer r.Close()
	return r.RemoveAll(n)
}

// Rename moves src to dst, creating the parent of dst: a whole staged version becomes
// published in one step.
func (b *DiskBackend) Rename(_ context.Context, src, dst string) error {
	from, err := name(src)
	if err != nil {
		return err
	}
	r, to, err := b.open(dst)
	if err != nil {
		return err
	}
	defer r.Close()
	if err := r.MkdirAll(path.Dir(to), 0o755); err != nil {
		return err
	}
	return r.Rename(from, to)
}

// Caps reports free-space checks and atomic rename, but no signed URLs.
func (b *DiskBackend) Caps() Capabilities {
	return Capabilities{FreeSpace: true, AtomicRename: true}
}

// writeTemp writes reader to a new .tmp-* file in the directory of n, created if needed, and
// returns its name; size, unless -1, must be the number of bytes read.
func writeTemp(r *os.Root, n string, reader io.Reader, size int64) (string, error) {
	if n == "." {
		return "", &fs.PathError{Op: "put", Path: "", Err: fs.ErrInvalid}
	}
	dir := path.Dir(n)
	if err := r.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp := path.Join(dir, ".tmp-"+rand.Text())
	f, err := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	written, err := io.Copy(f, reader)
	if err == nil && size >= 0 && written != size {
		err = fmt.Errorf("disk: wrote %d bytes to %s, expected %d", written, n, size)
	}
	if err == nil {
		err = f.Chmod(0o644)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = r.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

var (
	_ AbstractBackend = (*DiskBackend)(nil)
	_ Renamer         = (*DiskBackend)(nil)
	_ Described       = (*diskObject)(nil)
)
