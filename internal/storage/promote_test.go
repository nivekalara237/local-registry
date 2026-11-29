package storage

import (
	"context"
	"errors"
	"testing"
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
	if err := Promote(context.Background(), b, stagingPrefix, b, finalPrefix, stagedFiles, "release.json"); err != nil {
		t.Fatal(err)
	}
	checkPromoted(t, b, b)
}

func TestPromoteCopiesInOneBackend(t *testing.T) {
	d, _ := newDisk(t, staged)
	b := noRename{d}
	if err := Promote(context.Background(), b, stagingPrefix, b, finalPrefix, stagedFiles, "release.json"); err != nil {
		t.Fatal(err)
	}
	checkPromoted(t, b, b)
}

func TestPromoteStreamsAcrossBackends(t *testing.T) {
	staging, _ := newDisk(t, staged)
	store, _ := newDisk(t, nil)
	if err := Promote(context.Background(), staging, stagingPrefix, store, finalPrefix, stagedFiles, "release.json"); err != nil {
		t.Fatal(err)
	}
	checkPromoted(t, store, staging)
}

func TestPromoteRefusesAnExistingCommit(t *testing.T) {
	ctx := context.Background()
	d, _ := newDisk(t, staged)
	b := noRename{d}
	put(t, b, finalPrefix+"/release.json", "published")

	err := Promote(ctx, b, stagingPrefix, b, finalPrefix, stagedFiles, "release.json")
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

	if err := Promote(ctx, staging, stagingPrefix, store, finalPrefix, files, "release.json"); !errors.Is(err, ErrNotExist) {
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
	if err := Promote(context.Background(), staging, stagingPrefix, store, finalPrefix, []string{"a.bin"}, "release.json"); err != nil {
		t.Fatal(err)
	}
	if got := get(t, store, finalPrefix+"/a.bin"); got != "aaa" {
		t.Fatalf("a.bin = %q", got)
	}
}

func TestPromoteRemovesLeftovers(t *testing.T) {
	staging, _ := newDisk(t, staged)
	store, _ := newDisk(t, map[string]string{finalPrefix + "/old.bin": "interrupted"})
	if err := Promote(context.Background(), staging, stagingPrefix, store, finalPrefix, stagedFiles, "release.json"); err != nil {
		t.Fatal(err)
	}
	checkPromoted(t, store, staging)
	if ok, _ := Exists(context.Background(), store, finalPrefix+"/old.bin"); ok {
		t.Fatal("a leftover of an interrupted Promote joined the version")
	}
}
