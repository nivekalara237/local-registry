package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"testing"
	"time"
)

// noRename hides the Rename of a DiskBackend, as an object store has none.
type noRename struct{ AbstractBackend }

func (noRename) Caps() Capabilities { return Capabilities{} }

// staged is a staged version and its files, release.json being the commit.
var staged = map[string]string{
	"bin.local/.uploads/p/v/a.bin":         "aaa",
	"bin.local/.uploads/p/v/release.json":  `{"version":"v"}`,
	"bin.local/.uploads/p/v/registry.yaml": "name: p",
}

var stagedFiles = []string{"a.bin", "registry.yaml", "release.json"}

const (
	stagingPrefix = "bin.local/.uploads/p/v"
	finalPrefix   = "bin.local/assets/binaries/p/v"
)

func checkPromoted(t *testing.T, store, staging AbstractBackend) {
	t.Helper()
	ctx := context.Background()
	for _, f := range stagedFiles {
		if got := get(t, store, finalPrefix+"/"+f); got != staged[stagingPrefix+"/"+f] {
			t.Errorf("%s = %q", f, got)
		}
	}
	if ok, err := DirExists(ctx, staging, stagingPrefix); err != nil || ok {
		t.Errorf("staged version left: %v, %v", ok, err)
	}
}

func TestPromoteRenamesOnOneDisk(t *testing.T) {
	b, _ := newDisk(t, staged)
	if err := Promote(context.Background(), b, stagingPrefix, b, finalPrefix, stagedFiles, nil, "release.json"); err != nil {
		t.Fatal(err)
	}
	checkPromoted(t, b, b)
}

func TestPromoteCopiesInOneBackend(t *testing.T) {
	d, _ := newDisk(t, staged)
	b := noRename{d}
	if err := Promote(context.Background(), b, stagingPrefix, b, finalPrefix, stagedFiles, nil, "release.json"); err != nil {
		t.Fatal(err)
	}
	checkPromoted(t, b, b)
}

func TestPromoteStreamsAcrossBackends(t *testing.T) {
	staging, _ := newDisk(t, staged)
	store, _ := newDisk(t, nil)
	if err := Promote(context.Background(), staging, stagingPrefix, store, finalPrefix, stagedFiles, nil, "release.json"); err != nil {
		t.Fatal(err)
	}
	checkPromoted(t, store, staging)
}

func TestPromoteRefusesAnExistingCommit(t *testing.T) {
	ctx := context.Background()
	d, _ := newDisk(t, staged)
	b := noRename{d}
	put(t, b, finalPrefix+"/release.json", "published")

	err := Promote(ctx, b, stagingPrefix, b, finalPrefix, stagedFiles, nil, "release.json")
	if !errors.Is(err, ErrExists) {
		t.Fatalf("Promote err = %v, want ErrExists", err)
	}
	if got := get(t, b, finalPrefix+"/release.json"); got != "published" {
		t.Fatalf("Promote replaced the commit: %q", got)
	}
	if ok, _ := DirExists(ctx, b, stagingPrefix); !ok {
		t.Fatal("a failed Promote removed the staged version")
	}
}

func TestPromoteFailsOnAMissingFile(t *testing.T) {
	ctx := context.Background()
	staging, _ := newDisk(t, staged)
	store, _ := newDisk(t, nil)
	files := append([]string{"missing.bin"}, stagedFiles...)

	if err := Promote(ctx, staging, stagingPrefix, store, finalPrefix, files, nil, "release.json"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Promote err = %v, want ErrNotExist", err)
	}
	if ok, _ := Exists(ctx, store, finalPrefix+"/release.json"); ok {
		t.Fatal("the commit was written although a file failed")
	}
	if ok, _ := DirExists(ctx, staging, stagingPrefix); !ok {
		t.Fatal("a failed Promote removed the staged version")
	}
}

func TestPromoteWithoutCommit(t *testing.T) {
	staging, _ := newDisk(t, staged)
	store, _ := newDisk(t, nil)
	if err := Promote(context.Background(), staging, stagingPrefix, store, finalPrefix, []string{"a.bin"}, nil, "release.json"); err != nil {
		t.Fatal(err)
	}
	if got := get(t, store, finalPrefix+"/a.bin"); got != "aaa" {
		t.Fatalf("a.bin = %q", got)
	}
}

func TestPromoteRemovesLeftovers(t *testing.T) {
	staging, _ := newDisk(t, staged)
	store, _ := newDisk(t, map[string]string{finalPrefix + "/old.bin": "interrupted"})
	if err := Promote(context.Background(), staging, stagingPrefix, store, finalPrefix, stagedFiles, nil, "release.json"); err != nil {
		t.Fatal(err)
	}
	checkPromoted(t, store, staging)
	if ok, _ := Exists(context.Background(), store, finalPrefix+"/old.bin"); ok {
		t.Fatal("a leftover of an interrupted Promote joined the version")
	}
}

// slowStore is an object store that records its writes, waits delay in each Copy, and counts
// its Stat calls.
type slowStore struct {
	noRename
	delay  time.Duration
	mu     sync.Mutex
	writes []string
	stats  int
	fail   string // Copy of this source fails
}

func (s *slowStore) record(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes = append(s.writes, path.Base(key))
}

func (s *slowStore) Copy(ctx context.Context, src, dst string) error {
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
		return ctx.Err()
	}
	if path.Base(src) == s.fail {
		return errors.New("copy failed")
	}
	s.record(dst)
	return s.noRename.Copy(ctx, src, dst)
}

func (s *slowStore) PutIfAbsent(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) error {
	s.record(key)
	return s.noRename.PutIfAbsent(ctx, key, r, size, opts)
}

func (s *slowStore) Stat(ctx context.Context, key string) (Info, error) {
	s.mu.Lock()
	s.stats++
	s.mu.Unlock()
	return s.noRename.Stat(ctx, key)
}

func manyStaged(n int) (map[string]string, []string) {
	files := map[string]string{stagingPrefix + "/release.json": `{"version":"v"}`}
	names := []string{"release.json"}
	for i := range n {
		name := fmt.Sprintf("f%02d.bin", i)
		files[stagingPrefix+"/"+name] = name
		names = append(names, name)
	}
	return files, names
}

func TestPromoteCopiesInParallelAndCommitsLast(t *testing.T) {
	files, names := manyStaged(16)
	d, _ := newDisk(t, files)
	s := &slowStore{noRename: noRename{d}, delay: 50 * time.Millisecond}

	start := time.Now()
	if err := Promote(context.Background(), s, stagingPrefix, s, finalPrefix, names, nil, "release.json"); err != nil {
		t.Fatal(err)
	}
	// 16 copies of 50 ms, 8 at a time: about 100 ms, not 800.
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Fatalf("Promote took %s: copies are not parallel", took)
	}
	if len(s.writes) != len(names) || s.writes[len(s.writes)-1] != "release.json" {
		t.Fatalf("writes = %v: release.json must come last", s.writes)
	}
	for _, name := range names {
		if got := get(t, d, finalPrefix+"/"+name); got != files[stagingPrefix+"/"+name] {
			t.Errorf("%s = %q", name, got)
		}
	}
}

func TestPromoteParallelFailure(t *testing.T) {
	ctx := context.Background()
	files, names := manyStaged(16)
	d, _ := newDisk(t, files)
	s := &slowStore{noRename: noRename{d}, delay: time.Millisecond, fail: "f03.bin"}

	if err := Promote(ctx, s, stagingPrefix, s, finalPrefix, names, nil, "release.json"); err == nil || !strings.Contains(err.Error(), "copy failed") {
		t.Fatalf("Promote err = %v", err)
	}
	if ok, _ := Exists(ctx, d, finalPrefix+"/release.json"); ok {
		t.Fatal("the commit was written although a copy failed")
	}
	if ok, _ := DirExists(ctx, d, stagingPrefix); !ok {
		t.Fatal("a failed Promote removed the staged version")
	}
}

func TestPromoteWithKnownInfos(t *testing.T) {
	files, names := manyStaged(4)
	staging, _ := newDisk(t, files)
	store, _ := newDisk(t, nil)
	from := &slowStore{noRename: noRename{staging}}
	known := map[string]Info{}
	for _, name := range names {
		known[name] = Info{Size: int64(len(files[stagingPrefix+"/"+name]))}
	}
	if err := Promote(context.Background(), from, stagingPrefix, store, finalPrefix, names, known, "release.json"); err != nil {
		t.Fatal(err)
	}
	if from.stats != 0 {
		t.Fatalf("%d Stat calls with every Info known", from.stats)
	}
	for _, name := range names {
		if got := get(t, store, finalPrefix+"/"+name); got != files[stagingPrefix+"/"+name] {
			t.Errorf("%s = %q", name, got)
		}
	}
}

// failingStore fails the operations named in fail, with errFailing.
type failingStore struct {
	AbstractBackend
	fail map[string]bool
}

var errFailing = errors.New("failing store")

func (s failingStore) Caps() Capabilities { return Capabilities{} }

func (s failingStore) Stat(ctx context.Context, key string) (Info, error) {
	if s.fail["Stat"] {
		return Info{}, errFailing
	}
	return s.AbstractBackend.Stat(ctx, key)
}

func (s failingStore) DeletePrefix(ctx context.Context, prefix string) error {
	if s.fail["DeletePrefix"] {
		return errFailing
	}
	return s.AbstractBackend.DeletePrefix(ctx, prefix)
}

func (s failingStore) PutIfAbsent(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) error {
	if s.fail["PutIfAbsent"] {
		return errFailing
	}
	return s.AbstractBackend.PutIfAbsent(ctx, key, r, size, opts)
}

// Open hides the Info of the object: transfer must Stat it.
func (s failingStore) Open(ctx context.Context, key string) (Object, error) {
	o, err := s.AbstractBackend.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	return struct{ Object }{o}, nil
}

func TestPromoteFailures(t *testing.T) {
	ctx := context.Background()
	for _, op := range []string{"Stat", "DeletePrefix", "PutIfAbsent"} {
		staging, _ := newDisk(t, staged)
		disk, _ := newDisk(t, nil)
		store := failingStore{disk, map[string]bool{op: true}}
		if err := Promote(ctx, staging, stagingPrefix, store, finalPrefix, stagedFiles, nil, "release.json"); !errors.Is(err, errFailing) {
			t.Fatalf("%s failing: Promote = %v", op, err)
		}
		if ok, _ := DirExists(ctx, staging, stagingPrefix); !ok {
			t.Fatalf("%s failing: the staged version is gone", op)
		}
	}
	// An object without Info, and no known Info: its size comes from a Stat of the source.
	disk, _ := newDisk(t, staged)
	staging := failingStore{disk, nil}
	store, _ := newDisk(t, nil)
	if err := Promote(ctx, staging, stagingPrefix, store, finalPrefix, stagedFiles, nil, "release.json"); err != nil {
		t.Fatal(err)
	}
	checkPromoted(t, store, staging)
	disk, _ = newDisk(t, staged)
	staging = failingStore{disk, map[string]bool{"Stat": true}}
	store, _ = newDisk(t, nil)
	if err := Promote(ctx, staging, stagingPrefix, store, finalPrefix, []string{"a.bin"}, nil, "release.json"); !errors.Is(err, errFailing) {
		t.Fatalf("Stat of the source failing: Promote = %v", err)
	}
}
