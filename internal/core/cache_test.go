package core_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/core"
	"github.com/nivekalara237/local-registry/internal/storage"
)

func TestReadCache(t *testing.T) {
	c := core.NewReadCache(time.Hour)
	loads := 0
	load := func() (any, error) { loads++; return loads, nil }

	if v, _ := c.Get("k", load); v != 1 {
		t.Fatalf("first Get = %v", v)
	}
	if v, _ := c.Get("k", load); v != 1 || loads != 1 {
		t.Fatalf("cached Get = %v after %d loads", v, loads)
	}
	c.Invalidate()
	if v, _ := c.Get("k", load); v != 2 {
		t.Fatalf("Get after Invalidate = %v", v)
	}

	// Errors are not kept, not even ErrNotFound.
	fails := 0
	for range 2 {
		_, _ = c.Get("missing", func() (any, error) { fails++; return nil, core.ErrNotFound })
	}
	if fails != 2 {
		t.Fatalf("an error was cached: %d loads", fails)
	}

	// A value loaded while Invalidate runs is not kept.
	_, _ = c.Get("race", func() (any, error) { c.Invalidate(); return "stale", nil })
	if v, _ := c.Get("race", func() (any, error) { return "fresh", nil }); v != "fresh" {
		t.Fatalf("a value loaded across Invalidate was kept: %v", v)
	}

	// Expired entries are loaded again; a nil cache or a ttl of 0 keeps nothing.
	short := core.NewReadCache(time.Nanosecond)
	_, _ = short.Get("k", func() (any, error) { return 1, nil })
	time.Sleep(time.Millisecond)
	if v, _ := short.Get("k", func() (any, error) { return 2, nil }); v != 2 {
		t.Fatalf("expired entry served: %v", v)
	}
	for _, c := range []*core.ReadCache{nil, core.NewReadCache(0)} {
		n := 0
		for range 2 {
			_, _ = c.Get("k", func() (any, error) { n++; return n, nil })
		}
		if n != 2 {
			t.Fatalf("cache %v kept a value", c)
		}
		c.Invalidate()
	}
}

// walkCounter counts the Walks of a backend.
type walkCounter struct {
	storage.AbstractBackend
	walks int
}

func (w *walkCounter) Walk(ctx context.Context, prefix string, fn func(string, storage.Entry) error) error {
	w.walks++
	return w.AbstractBackend.Walk(ctx, prefix, fn)
}

func TestStagingUsage(t *testing.T) {
	ctx := context.Background()
	b := &walkCounter{AbstractBackend: storage.NewDisk(t.TempDir())}
	const uploads, v1, v2 = "bin.local/.uploads", "bin.local/.uploads/p/v1", "bin.local/.uploads/p/v2"
	for key, body := range map[string]string{v1 + "/a": "aaa", v1 + "/b": "bb", v2 + "/c": "c"} {
		if err := b.Put(ctx, key, strings.NewReader(body), int64(len(body)), storage.PutOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(u *core.StagingUsage, name string, wantBytes int64, wantFiles int, wantExisting, wantAll int64) {
		t.Helper()
		bytes, files, existing, all, err := u.Usage(ctx, b, uploads, v1, name)
		if err != nil || bytes != wantBytes || files != wantFiles || existing != wantExisting || all != wantAll {
			t.Fatalf("Usage(v1, %s) = %d, %d, %d, %d, %v; want %d, %d, %d, %d",
				name, bytes, files, existing, all, err, wantBytes, wantFiles, wantExisting, wantAll)
		}
	}

	u := &core.StagingUsage{}
	check(u, "a", 5, 2, 3, 6)
	check(u, "new", 5, 2, -1, 6)
	if b.walks != 1 {
		t.Fatalf("%d walks, want 1", b.walks)
	}
	u.Set(v1, "a", 10) // replaced
	u.Set(v1, "new", 1)
	check(u, "a", 13, 3, 10, 14)
	u.Remove(v1, "b")
	check(u, "b", 11, 2, -1, 12)
	if b.walks != 1 {
		t.Fatalf("Set and Remove walked: %d walks", b.walks)
	}
	u.Reset()
	check(u, "a", 5, 2, 3, 6) // from the backend again
	if b.walks != 2 {
		t.Fatalf("Reset did not walk again: %d walks", b.walks)
	}

	// Empty staging, and a nil tracker.
	empty := &core.StagingUsage{}
	if bytes, files, existing, all, err := empty.Usage(ctx, storage.NewDisk(t.TempDir()), uploads, v1, "a"); err != nil || bytes != 0 || files != 0 || existing != -1 || all != 0 {
		t.Fatalf("empty Usage = %d, %d, %d, %d, %v", bytes, files, existing, all, err)
	}
	var none *core.StagingUsage
	none.Set(v1, "a", 1)
	none.Remove(v1, "a")
	none.Reset()
}

func TestLayoutCaches(t *testing.T) {
	disk := core.NewLayout(t.TempDir())
	if disk.Cache() != nil || disk.StagingUsage() != nil || disk.WithReadCache(time.Hour).Cache() != nil {
		t.Fatal("the disk is cached")
	}
	remote := noDirs{storage.NewDisk(t.TempDir())}
	l := core.NewLayoutWith(t.TempDir(), remote, remote)
	if l.Cache() == nil || l.StagingUsage() == nil {
		t.Fatal("an object store is not cached")
	}
	if l.WithReadCache(time.Hour).Cache() == l.Cache() {
		t.Fatal("WithReadCache kept the old cache")
	}
	local := core.NewLayoutWith(t.TempDir(), remote, storage.NewDisk(t.TempDir()))
	if local.Cache() == nil || local.StagingUsage() != nil {
		t.Fatal("a local staging is tracked, or a remote store not cached")
	}
}

// noDirs is a DiskBackend that reports no directories, as an object store.
type noDirs struct{ storage.AbstractBackend }

func (noDirs) Caps() storage.Capabilities { return storage.Capabilities{} }

// hookWalk runs during before each Walk of a backend, or fails it with err.
type hookWalk struct {
	storage.AbstractBackend
	during func()
	err    error
}

func (h *hookWalk) Walk(ctx context.Context, prefix string, fn func(string, storage.Entry) error) error {
	if h.err != nil {
		return h.err
	}
	if h.during != nil {
		h.during()
	}
	return h.AbstractBackend.Walk(ctx, prefix, fn)
}

func TestStagingUsageEdges(t *testing.T) {
	ctx := context.Background()
	disk := storage.NewDisk(t.TempDir())
	const uploads, v1 = "bin.local/.uploads", "bin.local/.uploads/p/v1"
	if err := disk.Put(ctx, v1+"/a", strings.NewReader("aaa"), 3, storage.PutOptions{}); err != nil {
		t.Fatal(err)
	}

	// Set and Remove before the first walk only invalidate it.
	u := &core.StagingUsage{}
	u.Set(v1, "x", 100)
	u.Remove(v1, "a")
	if bytes, _, _, _, err := u.Usage(ctx, disk, uploads, v1, "a"); err != nil || bytes != 3 {
		t.Fatalf("Usage after early Set/Remove = %d, %v", bytes, err)
	}

	// A walk that fails is not kept: the next Usage walks again.
	failing := &hookWalk{AbstractBackend: disk, err: errors.New("walk failed")}
	u = &core.StagingUsage{}
	if _, _, _, _, err := u.Usage(ctx, failing, uploads, v1, "a"); err == nil {
		t.Fatal("Usage on a failing walk")
	}
	failing.err = nil
	if bytes, _, _, _, err := u.Usage(ctx, failing, uploads, v1, "a"); err != nil || bytes != 3 {
		t.Fatalf("Usage after a failed walk = %d, %v", bytes, err)
	}

	// A change during the walk: this walk answers, but is not kept.
	u = &core.StagingUsage{}
	walks := 0
	changing := &hookWalk{AbstractBackend: disk, during: func() {
		walks++
		if walks == 1 {
			u.Set(v1, "b", 5)
		}
	}}
	if bytes, _, _, _, err := u.Usage(ctx, changing, uploads, v1, "a"); err != nil || bytes != 3 {
		t.Fatalf("Usage changed while walking = %d, %v", bytes, err)
	}
	if _, _, _, _, err := u.Usage(ctx, changing, uploads, v1, "a"); err != nil || walks != 2 {
		t.Fatalf("a walk changed meanwhile was kept: %d walks, %v", walks, err)
	}

	// Removing the last file of a version forgets the version.
	u.Remove(v1, "a")
	if bytes, files, _, all, err := u.Usage(ctx, changing, uploads, v1, "a"); err != nil || bytes != 0 || files != 0 || all != 0 {
		t.Fatalf("Usage after removing the last file = %d, %d, %d, %v", bytes, files, all, err)
	}
}
