package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// newDisk returns a DiskBackend on a new temp dir holding files (key → content).
func newDisk(t *testing.T, files map[string]string) (*DiskBackend, string) {
	t.Helper()
	root := t.TempDir()
	for key, content := range files {
		p := filepath.Join(root, filepath.FromSlash(key))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return NewDisk(root), root
}

func put(t *testing.T, b AbstractBackend, key, content string) {
	t.Helper()
	if err := b.Put(context.Background(), key, strings.NewReader(content), int64(len(content)), PutOptions{}); err != nil {
		t.Fatalf("Put(%q): %v", key, err)
	}
}

func get(t *testing.T, b AbstractBackend, key string) string {
	t.Helper()
	data, err := b.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("Get(%q): %v", key, err)
	}
	return string(data)
}

// noTemp fails when a .tmp-* file is left anywhere under root.
func noTemp(t *testing.T, root string) {
	t.Helper()
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), ".tmp-") {
			t.Errorf("temp file left: %s", p)
		}
		return nil
	})
}

func TestDiskStat(t *testing.T) {
	ctx := context.Background()
	b, root := newDisk(t, map[string]string{"a/b.txt": "hello"})
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(root, "a", "b.txt"), when, when); err != nil {
		t.Fatal(err)
	}

	info, err := b.Stat(ctx, "a/b.txt")
	if err != nil || info.Size != 5 || !info.ModTime.Equal(when) || info.Sha256 != "" {
		t.Fatalf("Stat = %+v, %v", info, err)
	}
	for _, key := range []string{"missing", "a/missing", "a", "", "../x", "/abs", "a//b.txt", "a/./b.txt"} {
		if _, err := b.Stat(ctx, key); !errors.Is(err, ErrNotExist) {
			t.Errorf("Stat(%q) err = %v, want ErrNotExist", key, err)
		}
	}
}

func TestDiskOpen(t *testing.T) {
	ctx := context.Background()
	b, _ := newDisk(t, map[string]string{"a/b.txt": "0123456789"})

	o, err := b.Open(ctx, "a/b.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	if _, err := o.Seek(4, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	rest, err := io.ReadAll(o)
	if err != nil || string(rest) != "456789" {
		t.Fatalf("read after Seek = %q, %v", rest, err)
	}
	for _, key := range []string{"missing", "a", "", "../x"} {
		if _, err := b.Open(ctx, key); !errors.Is(err, ErrNotExist) {
			t.Errorf("Open(%q) err = %v, want ErrNotExist", key, err)
		}
	}
}

func TestDiskSymlinksStayInsideRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	ctx := context.Background()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, root := newDisk(t, map[string]string{"in/real.txt": "real"})
	if err := os.Symlink(outside, filepath.Join(root, "in", "escape.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(root, "outdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.txt", filepath.Join(root, "in", "inner.txt")); err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{"in/escape.txt", "outdir/secret.txt"} {
		if _, err := b.Open(ctx, key); err == nil {
			t.Errorf("Open(%q) followed a link outside root", key)
		}
		if _, err := b.Get(ctx, key); err == nil {
			t.Errorf("Get(%q) followed a link outside root", key)
		}
		if _, err := b.Stat(ctx, key); err == nil {
			t.Errorf("Stat(%q) followed a link outside root", key)
		}
	}
	if err := b.Put(ctx, "outdir/new.txt", strings.NewReader("x"), 1, PutOptions{}); err == nil {
		t.Error("Put wrote through a link outside root")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(outside), "new.txt")); err == nil {
		t.Error("Put created a file outside root")
	}
	// A link that stays inside root is followed.
	if got := get(t, b, "in/inner.txt"); got != "real" {
		t.Errorf("Get(in/inner.txt) = %q", got)
	}
	// List and Walk leave links out.
	entries, err := b.List(ctx, "in")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != "real.txt" {
		t.Errorf("List(in) = %+v, want real.txt only", entries)
	}
	var keys []string
	if err := b.Walk(ctx, "", func(key string, _ Entry) error { keys = append(keys, key); return nil }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys, []string{"in/real.txt"}) {
		t.Errorf("Walk = %v", keys)
	}
}

func TestDiskGet(t *testing.T) {
	b, _ := newDisk(t, map[string]string{"a.txt": "content"})
	if got := get(t, b, "a.txt"); got != "content" {
		t.Fatalf("Get = %q", got)
	}
	if _, err := b.Get(context.Background(), "missing"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Get(missing) err = %v", err)
	}
}

func TestDiskList(t *testing.T) {
	ctx := context.Background()
	b, root := newDisk(t, map[string]string{"p/v1/a.bin": "aaa", "p/v2/b.bin": "b", "p/index.json": "{}"})
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	entries, err := b.List(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name)
		if e.Name == "index.json" && (e.IsDir || e.Size != 2 || e.ModTime.IsZero()) {
			t.Errorf("index.json entry = %+v", e)
		}
		if strings.HasPrefix(e.Name, "v") && !e.IsDir {
			t.Errorf("%s is listed as a file", e.Name)
		}
	}
	if !slices.Equal(got, []string{"index.json", "v1", "v2"}) {
		t.Fatalf("List(p) = %v", got)
	}

	if entries, err := b.List(ctx, "empty"); err != nil || len(entries) != 0 {
		t.Fatalf("List(empty) = %v, %v; want an empty list", entries, err)
	}
	if entries, err := b.List(ctx, ""); err != nil || len(entries) != 2 {
		t.Fatalf("List(root) = %v, %v", entries, err)
	}
	for _, key := range []string{"missing", "p/index.json", "../x"} {
		if _, err := b.List(ctx, key); !errors.Is(err, ErrNotExist) {
			t.Errorf("List(%q) err = %v, want ErrNotExist", key, err)
		}
	}
}

func TestDiskWalk(t *testing.T) {
	ctx := context.Background()
	b, root := newDisk(t, map[string]string{"p/v1/a.bin": "aaa", "p/v1/sub/b.bin": "bb", "p/c.json": "c", "q/d": "d"})
	if err := os.MkdirAll(filepath.Join(root, "p", "emptydir"), 0o755); err != nil {
		t.Fatal(err)
	}

	got := map[string]int64{}
	err := b.Walk(ctx, "p", func(key string, e Entry) error {
		if e.IsDir || e.Name != filepath.Base(key) {
			t.Errorf("entry of %s = %+v", key, e)
		}
		got[key] = e.Size
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"p/c.json": 1, "p/v1/a.bin": 3, "p/v1/sub/b.bin": 2}
	if len(got) != len(want) {
		t.Fatalf("Walk(p) = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("Walk(p) = %v, want %v", got, want)
		}
	}

	n := 0
	if err := b.Walk(ctx, "", func(string, Entry) error { n++; return nil }); err != nil || n != 4 {
		t.Fatalf("Walk(root) saw %d files, %v", n, err)
	}
	if err := b.Walk(ctx, "missing", func(string, Entry) error { return nil }); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Walk(missing) err = %v", err)
	}
	stop := errors.New("stop")
	if err := b.Walk(ctx, "p", func(string, Entry) error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("Walk did not return the error of fn: %v", err)
	}
	if err := b.Walk(ctx, "../x", func(string, Entry) error { return nil }); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Walk(../x) err = %v", err)
	}
}

func TestDiskPut(t *testing.T) {
	ctx := context.Background()
	b, root := newDisk(t, nil)

	put(t, b, "a/b/c.txt", "first")
	put(t, b, "a/b/c.txt", "second") // replaces
	if got := get(t, b, "a/b/c.txt"); got != "second" {
		t.Fatalf("Get = %q", got)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(root, "a", "b", "c.txt"))
		if err != nil || fi.Mode().Perm() != 0o644 {
			t.Fatalf("mode = %v, %v; want 0644", fi.Mode(), err)
		}
	}
	// An unknown size is accepted.
	if err := b.Put(ctx, "u.txt", strings.NewReader("abc"), -1, PutOptions{}); err != nil || get(t, b, "u.txt") != "abc" {
		t.Fatalf("Put with size -1: %v", err)
	}
	// A short read fails and leaves the previous content.
	if err := b.Put(ctx, "a/b/c.txt", strings.NewReader("xy"), 10, PutOptions{}); err == nil {
		t.Fatal("Put accepted fewer bytes than size")
	}
	if got := get(t, b, "a/b/c.txt"); got != "second" {
		t.Fatalf("failed Put changed the content: %q", got)
	}
	// A reader error fails too.
	boom := errors.New("boom")
	if err := b.Put(ctx, "e.txt", io.MultiReader(strings.NewReader("x"), errReader{boom}), -1, PutOptions{}); !errors.Is(err, boom) {
		t.Fatalf("Put err = %v, want the reader's", err)
	}
	if _, err := b.Stat(ctx, "e.txt"); !errors.Is(err, ErrNotExist) {
		t.Fatal("failed Put left its key")
	}
	for _, key := range []string{"", "../x", "/abs"} {
		if err := b.Put(ctx, key, strings.NewReader("x"), 1, PutOptions{}); err == nil {
			t.Errorf("Put(%q) succeeded", key)
		}
	}
	// A directory cannot be replaced by a file.
	if err := b.Put(ctx, "a/b", strings.NewReader("x"), 1, PutOptions{}); err == nil {
		t.Error("Put replaced a directory")
	}
	noTemp(t, root)
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func TestDiskPutFile(t *testing.T) {
	ctx := context.Background()
	b, root := newDisk(t, map[string]string{"tmp/upload-1": "payload"})
	src := filepath.Join(root, "tmp", "upload-1")

	if err := b.PutFile(ctx, "staging/p/v/file.bin", src, PutOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := get(t, b, "staging/p/v/file.bin"); got != "payload" {
		t.Fatalf("Get = %q", got)
	}
	if _, err := os.Stat(src); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("PutFile left its source: %v", err)
	}
	if err := b.PutFile(ctx, "x", filepath.Join(root, "missing"), PutOptions{}); err == nil {
		t.Fatal("PutFile of a missing file succeeded")
	}

	// Across filesystems the rename fails with EXDEV: the file is copied, then removed.
	old := rename
	rename = func(string, string) error { return &os.LinkError{Op: "rename", Err: syscall.EXDEV} }
	t.Cleanup(func() { rename = old })
	other := filepath.Join(t.TempDir(), "upload-2")
	if err := os.WriteFile(other, []byte("copied"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.PutFile(ctx, "staging/p/v/other.bin", other, PutOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := get(t, b, "staging/p/v/other.bin"); got != "copied" {
		t.Fatalf("Get = %q", got)
	}
	if _, err := os.Stat(other); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("PutFile left its source after a copy: %v", err)
	}
	if err := b.PutFile(ctx, "y", filepath.Join(root, "missing"), PutOptions{}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("PutFile copy of a missing file err = %v", err)
	}
	noTemp(t, root)
	for _, key := range []string{"", "../x"} {
		if err := b.PutFile(ctx, key, src, PutOptions{}); err == nil {
			t.Errorf("PutFile(%q) succeeded", key)
		}
	}
}

func TestDiskPutIfAbsent(t *testing.T) {
	ctx := context.Background()
	b, root := newDisk(t, nil)

	if err := b.PutIfAbsent(ctx, "p/v/release.json", strings.NewReader("one"), 3, PutOptions{}); err != nil {
		t.Fatal(err)
	}
	err := b.PutIfAbsent(ctx, "p/v/release.json", strings.NewReader("two"), 3, PutOptions{})
	if !errors.Is(err, ErrExists) {
		t.Fatalf("second PutIfAbsent err = %v, want ErrExists", err)
	}
	if got := get(t, b, "p/v/release.json"); got != "one" {
		t.Fatalf("PutIfAbsent replaced the key: %q", got)
	}
	if err := b.PutIfAbsent(ctx, "short", strings.NewReader("x"), 5, PutOptions{}); err == nil {
		t.Fatal("PutIfAbsent accepted fewer bytes than size")
	}
	if err := b.PutIfAbsent(ctx, "../x", strings.NewReader("x"), 1, PutOptions{}); err == nil {
		t.Fatal("PutIfAbsent(../x) succeeded")
	}
	noTemp(t, root)
}

func TestDiskCopy(t *testing.T) {
	ctx := context.Background()
	b, root := newDisk(t, map[string]string{"p/v/release.json": "doc", "p/release.json": "old"})

	if err := b.Copy(ctx, "p/v/release.json", "p/release.json"); err != nil {
		t.Fatal(err)
	}
	if got := get(t, b, "p/release.json"); got != "doc" {
		t.Fatalf("copy = %q", got)
	}
	if err := b.Copy(ctx, "p/v/release.json", "q/new/release.json"); err != nil || get(t, b, "q/new/release.json") != "doc" {
		t.Fatalf("Copy to a new directory: %v", err)
	}
	if err := b.Copy(ctx, "missing", "x"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Copy(missing) err = %v", err)
	}
	noTemp(t, root)
}

func TestDiskDelete(t *testing.T) {
	ctx := context.Background()
	b, _ := newDisk(t, map[string]string{"a/b.txt": "x"})

	if err := b.Delete(ctx, "a/b.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Stat(ctx, "a/b.txt"); !errors.Is(err, ErrNotExist) {
		t.Fatal("Delete left the key")
	}
	if err := b.Delete(ctx, "a/b.txt"); err != nil {
		t.Fatalf("Delete of a missing key: %v", err)
	}
	if err := b.Delete(ctx, "missing/dir/x"); err != nil {
		t.Fatalf("Delete under a missing directory: %v", err)
	}
	if err := b.Delete(ctx, "../x"); err == nil {
		t.Fatal("Delete(../x) succeeded")
	}
}

func TestDiskDeletePrefix(t *testing.T) {
	ctx := context.Background()
	b, root := newDisk(t, map[string]string{"s/p/v/a": "a", "s/p/v/sub/b": "b", "s/p/w/c": "c"})

	if err := b.DeletePrefix(ctx, "s/p/v"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "s", "p", "v")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("DeletePrefix left the directory")
	}
	if got := get(t, b, "s/p/w/c"); got != "c" {
		t.Fatal("DeletePrefix removed a sibling")
	}
	if err := b.DeletePrefix(ctx, "s/missing"); err != nil {
		t.Fatalf("DeletePrefix of a missing prefix: %v", err)
	}
	if err := b.DeletePrefix(ctx, ""); err == nil {
		t.Fatal("DeletePrefix(\"\") removed the whole root")
	}
	if err := b.DeletePrefix(ctx, "../x"); err == nil {
		t.Fatal("DeletePrefix(../x) succeeded")
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatal(err)
	}
}

func TestDiskRename(t *testing.T) {
	ctx := context.Background()
	b, root := newDisk(t, map[string]string{"staging/p/v/a.bin": "a", "staging/p/v/release.json": "r"})

	if err := b.Rename(ctx, "staging/p/v", "binaries/p/v"); err != nil {
		t.Fatal(err)
	}
	if get(t, b, "binaries/p/v/a.bin") != "a" || get(t, b, "binaries/p/v/release.json") != "r" {
		t.Fatal("Rename lost files")
	}
	if _, err := os.Stat(filepath.Join(root, "staging", "p", "v")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("Rename left the source")
	}
	if err := b.Rename(ctx, "staging/missing", "binaries/x"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Rename of a missing source err = %v", err)
	}
	if err := b.Rename(ctx, "../x", "y"); err == nil {
		t.Fatal("Rename(../x) succeeded")
	}
	if err := b.Rename(ctx, "binaries/p/v", "../y"); err == nil {
		t.Fatal("Rename to ../y succeeded")
	}
}

func TestDiskCaps(t *testing.T) {
	if c := NewDisk(t.TempDir()).Caps(); !c.FreeSpace || !c.AtomicRename || c.SignedURL {
		t.Fatalf("Caps = %+v", c)
	}
}

func TestDiskMissingRoot(t *testing.T) {
	ctx := context.Background()
	b := NewDisk(filepath.Join(t.TempDir(), "missing"))
	if _, err := b.Stat(ctx, "a"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Stat err = %v", err)
	}
	if _, err := b.List(ctx, ""); !errors.Is(err, ErrNotExist) {
		t.Fatalf("List err = %v", err)
	}
	if err := b.Put(ctx, "a", bytes.NewReader(nil), 0, PutOptions{}); err == nil {
		t.Fatal("Put under a missing root succeeded")
	}
}

func TestExistsAndDirExists(t *testing.T) {
	ctx := context.Background()
	b, root := newDisk(t, map[string]string{"p/v/a.bin": "a"})
	if err := os.MkdirAll(filepath.Join(root, "p", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]bool{"p/v/a.bin": true, "p/v": false, "missing": false} {
		if got, err := Exists(ctx, b, key); err != nil || got != want {
			t.Errorf("Exists(%q) = %v, %v; want %v", key, got, err, want)
		}
	}
	for key, want := range map[string]bool{"p/v": true, "p/empty": true, "p/v/a.bin": false, "missing": false} {
		if got, err := DirExists(ctx, b, key); err != nil || got != want {
			t.Errorf("DirExists(%q) = %v, %v; want %v", key, got, err, want)
		}
	}
}
