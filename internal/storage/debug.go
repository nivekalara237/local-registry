package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"
)

type debugBackend struct {
	b    AbstractBackend
	name string
}

type debugRenamer struct {
	*debugBackend
}

// Debug returns b with each of its operations written at the debug level, under name (disk, s3):
// the operation, its keys, the size, how long it took and its error. It keeps Renamer when b
// has it, and CopySized falls back to Copy when b has no SizedCopier.
func Debug(b AbstractBackend, name string) AbstractBackend {
	d := &debugBackend{b: b, name: name}
	if _, ok := b.(Renamer); ok {
		return &debugRenamer{d}
	}
	return d
}

// Name is the name Debug gave b, or "storage" for a backend Debug did not wrap.
func Name(b AbstractBackend) string {
	switch d := b.(type) {
	case *debugBackend:
		return d.name
	case *debugRenamer:
		return d.name
	}
	return "storage"
}

// log writes one operation that began at start; a missing key is written as such, not as an error.
func (d *debugBackend) log(ctx context.Context, op string, start time.Time, err error, attrs ...any) {
	attrs = append([]any{"backend", d.name, "op", op}, attrs...)
	attrs = append(attrs, "duration", time.Since(start))
	switch {
	case errors.Is(err, ErrNotExist):
		attrs = append(attrs, "missing", true)
	case err != nil:
		attrs = append(attrs, "error", err)
	}
	slog.DebugContext(ctx, "storage", attrs...)
}

// Stat is Stat of the wrapped backend, written.
func (d *debugBackend) Stat(ctx context.Context, key string) (Info, error) {
	start := time.Now()
	info, err := d.b.Stat(ctx, key)
	d.log(ctx, "Stat", start, err, "key", key, "size", info.Size)
	return info, err
}

// Open is Open of the wrapped backend, written; the object is returned as is.
func (d *debugBackend) Open(ctx context.Context, key string) (Object, error) {
	start := time.Now()
	o, err := d.b.Open(ctx, key)
	attrs := []any{"key", key}
	if desc, ok := o.(Described); ok && err == nil {
		attrs = append(attrs, "size", desc.Info().Size)
	}
	d.log(ctx, "Open", start, err, attrs...)
	return o, err
}

// Get is Get of the wrapped backend, written.
func (d *debugBackend) Get(ctx context.Context, key string) ([]byte, error) {
	start := time.Now()
	data, err := d.b.Get(ctx, key)
	d.log(ctx, "Get", start, err, "key", key, "size", len(data))
	return data, err
}

// List is List of the wrapped backend, written.
func (d *debugBackend) List(ctx context.Context, prefix string) ([]Entry, error) {
	start := time.Now()
	entries, err := d.b.List(ctx, prefix)
	d.log(ctx, "List", start, err, "prefix", prefix, "entries", len(entries))
	return entries, err
}

// Walk is Walk of the wrapped backend, written with the number of objects walked.
func (d *debugBackend) Walk(ctx context.Context, prefix string, fn func(key string, e Entry) error) error {
	start := time.Now()
	n := 0
	err := d.b.Walk(ctx, prefix, func(key string, e Entry) error {
		n++
		return fn(key, e)
	})
	d.log(ctx, "Walk", start, err, "prefix", prefix, "objects", n)
	return err
}

// Put is Put of the wrapped backend, written.
func (d *debugBackend) Put(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) error {
	start := time.Now()
	err := d.b.Put(ctx, key, r, size, opts)
	d.log(ctx, "Put", start, err, "key", key, "size", size)
	return err
}

// PutFile is PutFile of the wrapped backend, written.
func (d *debugBackend) PutFile(ctx context.Context, key, localPath string, opts PutOptions) error {
	start := time.Now()
	err := d.b.PutFile(ctx, key, localPath, opts)
	d.log(ctx, "PutFile", start, err, "key", key)
	return err
}

// PutIfAbsent is PutIfAbsent of the wrapped backend, written.
func (d *debugBackend) PutIfAbsent(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) error {
	start := time.Now()
	err := d.b.PutIfAbsent(ctx, key, r, size, opts)
	d.log(ctx, "PutIfAbsent", start, err, "key", key, "size", size)
	return err
}

// Copy is Copy of the wrapped backend, written when it starts and when it ends: a copy inside
// an object store moves no byte through the server, but may take a while.
func (d *debugBackend) Copy(ctx context.Context, src, dst string) error {
	slog.DebugContext(ctx, "storage copy started", "backend", d.name, "src", src, "dst", dst)
	start := time.Now()
	err := d.b.Copy(ctx, src, dst)
	d.log(ctx, "Copy", start, err, "src", src, "dst", dst)
	return err
}

// CopySized is CopySized of the wrapped backend, or its Copy when it has none, written as Copy.
func (d *debugBackend) CopySized(ctx context.Context, src, dst string, known Info) error {
	c, ok := d.b.(SizedCopier)
	if !ok {
		return d.Copy(ctx, src, dst)
	}
	slog.DebugContext(ctx, "storage copy started", "backend", d.name, "src", src, "dst", dst, "size", known.Size)
	start := time.Now()
	err := c.CopySized(ctx, src, dst, known)
	d.log(ctx, "CopySized", start, err, "src", src, "dst", dst, "size", known.Size)
	return err
}

// Delete is Delete of the wrapped backend, written.
func (d *debugBackend) Delete(ctx context.Context, key string) error {
	start := time.Now()
	err := d.b.Delete(ctx, key)
	d.log(ctx, "Delete", start, err, "key", key)
	return err
}

// DeletePrefix is DeletePrefix of the wrapped backend, written.
func (d *debugBackend) DeletePrefix(ctx context.Context, prefix string) error {
	start := time.Now()
	err := d.b.DeletePrefix(ctx, prefix)
	d.log(ctx, "DeletePrefix", start, err, "prefix", prefix)
	return err
}

// SignedURL is SignedURL of the wrapped backend, written without the URL: it grants access to
// the object until it expires. A backend that cannot sign fails; Caps tells which one can.
func (d *debugBackend) SignedURL(ctx context.Context, key, filename string, ttl time.Duration) (string, error) {
	signer, ok := d.b.(Signer)
	if !ok {
		return "", fmt.Errorf("%s: signed URLs are not supported", d.name)
	}
	start := time.Now()
	u, err := signer.SignedURL(ctx, key, filename, ttl)
	d.log(ctx, "SignedURL", start, err, "key", key, "ttl", ttl)
	return u, err
}

// Caps is Caps of the wrapped backend.
func (d *debugBackend) Caps() Capabilities {
	return d.b.Caps()
}

func (d *debugBackend) Name() string {
	return "debug"
}

// Rename is Rename of the wrapped backend, written.
func (d *debugRenamer) Rename(ctx context.Context, src, dst string) error {
	start := time.Now()
	err := d.b.(Renamer).Rename(ctx, src, dst)
	d.log(ctx, "Rename", start, err, "src", src, "dst", dst)
	return err
}

var (
	_ AbstractBackend = (*debugBackend)(nil)
	_ SizedCopier     = (*debugBackend)(nil)
	_ Signer          = (*debugBackend)(nil)
	_ Renamer         = (*debugRenamer)(nil)
)
