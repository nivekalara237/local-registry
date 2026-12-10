package fs_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/core"
	regfs "github.com/nivekalara237/local-registry/internal/fs"
	"github.com/nivekalara237/local-registry/internal/storage"
	"github.com/nivekalara237/local-registry/internal/testutil"
)

func TestPurgeStaleUploads(t *testing.T) {
	root := t.TempDir()
	s := core.NewRegistry(root)
	a, auditPath := testutil.TempAudit(t)
	s.Audit = a
	l := core.NewLayout(root)

	stale, _ := l.StagingDir("gitlab", "v1")
	fresh, _ := l.StagingDir("github", "v2")
	testutil.WriteFile(t, filepath.Join(stale, "a.bin"), "12345")
	testutil.WriteFile(t, filepath.Join(fresh, "a.bin"), "x")
	testutil.Age(t, filepath.Join(stale, "a.bin"), 48*time.Hour)
	testutil.Age(t, stale, 48*time.Hour)
	oldTmp := filepath.Join(l.UploadTmpDir(), "upload-old")
	newTmp := filepath.Join(l.UploadTmpDir(), "upload-new")
	testutil.WriteFile(t, oldTmp, "x")
	testutil.WriteFile(t, newTmp, "x")
	testutil.Age(t, oldTmp, 48*time.Hour)
	published := filepath.Join(l.BinariesDir(), "gitlab", "v0", "a.bin")
	testutil.WriteFile(t, published, "x")
	testutil.Age(t, published, 48*time.Hour)

	regfs.PurgeStaleUploads(s, 24*time.Hour, 24*time.Hour, time.Now())

	for path, wantExists := range map[string]bool{
		stale:                                   false,
		filepath.Join(l.UploadsDir(), "gitlab"): false, // emptied product dir is removed
		fresh:                                   true,
		oldTmp:                                  false,
		newTmp:                                  true,
		published:                               true, // published versions are never purged
	} {
		if _, err := os.Stat(path); (err == nil) != wantExists {
			t.Errorf("%s: exists = %v, want %v", path, err == nil, wantExists)
		}
	}
	events := testutil.ReadAudit(t, auditPath)
	if len(events) != 2 || events[0]["event"] != "staging_purged" || events[0]["product"] != "gitlab" ||
		events[0]["version"] != "v1" || events[0]["bytes"] != float64(5) || events[0]["files"] != float64(1) ||
		events[1]["event"] != "tmp_purged" || events[1]["files"] != float64(1) {
		t.Fatalf("audit events = %v", events)
	}
}

// objectStore hides the directories of a DiskBackend, as an object store has none.
type objectStore struct{ storage.AbstractBackend }

func (objectStore) Caps() storage.Capabilities { return storage.Capabilities{} }

func TestPurgeOrphanVersions(t *testing.T) {
	root, storeDir := t.TempDir(), t.TempDir()
	s := core.NewRegistry(root)
	a, auditPath := testutil.TempAudit(t)
	s.Audit = a
	s.Layout = core.NewLayoutWith(root, objectStore{storage.NewDisk(storeDir)}, storage.NewDisk(root))

	bins := filepath.Join(storeDir, "bin.local", "assets", "binaries")
	orphan := filepath.Join(bins, "gitlab", "v1", "a.bin")
	recent := filepath.Join(bins, "gitlab", "v2", "a.bin")
	published := filepath.Join(bins, "gitlab", "v0")
	testutil.WriteFile(t, orphan, "12345")
	testutil.WriteFile(t, recent, "x")
	testutil.WriteFile(t, filepath.Join(published, "a.bin"), "x")
	testutil.WriteFile(t, filepath.Join(published, "release.json"), "{}")
	testutil.WriteFile(t, filepath.Join(bins, "gitlab", "release.json"), "{}") // latest, not a version
	for _, p := range []string{orphan, filepath.Join(published, "a.bin"), filepath.Join(published, "release.json")} {
		testutil.Age(t, p, 48*time.Hour)
	}

	regfs.PurgeStaleUploads(s, 24*time.Hour, 24*time.Hour, time.Now())

	for path, wantExists := range map[string]bool{
		filepath.Dir(orphan):              false,
		recent:                            true, // may be a publication in progress
		filepath.Join(published, "a.bin"): true,
		filepath.Join(bins, "gitlab", "release.json"): true,
	} {
		if _, err := os.Stat(path); (err == nil) != wantExists {
			t.Errorf("%s: exists = %v, want %v", path, err == nil, wantExists)
		}
	}
	events := testutil.ReadAudit(t, auditPath)
	if len(events) != 1 || events[0]["event"] != "orphan_purged" || events[0]["product"] != "gitlab" ||
		events[0]["version"] != "v1" || events[0]["bytes"] != float64(5) || events[0]["files"] != float64(1) {
		t.Fatalf("audit events = %v", events)
	}
}

func TestPurgeUploadParts(t *testing.T) {
	root, stagingDir := t.TempDir(), t.TempDir()
	s := core.NewRegistry(root)
	a, auditPath := testutil.TempAudit(t)
	s.Audit = a
	staging := objectStore{storage.NewDisk(stagingDir)}
	s.Layout = core.NewLayoutWith(root, staging, staging)

	parts := filepath.Join(stagingDir, filepath.FromSlash(s.Layout.UploadPartsKey()))
	old, recent := filepath.Join(parts, "OLD"), filepath.Join(parts, "NEW")
	testutil.WriteFile(t, old, "x")
	testutil.WriteFile(t, recent, "x")
	testutil.Age(t, old, 48*time.Hour)

	regfs.PurgeStaleUploads(s, 24*time.Hour, 24*time.Hour, time.Now())

	if _, err := os.Stat(old); err == nil {
		t.Error("stale upload part not purged")
	}
	if _, err := os.Stat(recent); err != nil {
		t.Error("upload part in progress purged")
	}
	events := testutil.ReadAudit(t, auditPath)
	if len(events) != 1 || events[0]["event"] != "tmp_purged" || events[0]["files"] != float64(1) {
		t.Fatalf("audit events = %v", events)
	}
}

func TestPurgeUploadSessions(t *testing.T) {
	root := t.TempDir()
	s := core.NewRegistry(root)
	a, auditPath := testutil.TempAudit(t)
	s.Audit = a
	sessions := s.Layout.UploadSessionsDir()
	old, active := filepath.Join(sessions, "OLD"), filepath.Join(sessions, "ACTIVE")
	testutil.WriteFile(t, filepath.Join(old, "data"), "x")
	testutil.WriteFile(t, filepath.Join(active, "data"), "x")
	testutil.Age(t, old, 48*time.Hour)

	// No session ttl: nothing is removed.
	regfs.PurgeStaleUploads(s, 24*time.Hour, 0, time.Now())
	if _, err := os.Stat(old); err != nil {
		t.Fatal("session purged without a session ttl")
	}
	regfs.PurgeStaleUploads(s, 24*time.Hour, 24*time.Hour, time.Now())
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("expired session not purged")
	}
	if _, err := os.Stat(active); err != nil {
		t.Error("active session purged")
	}
	events := testutil.ReadAudit(t, auditPath)
	if len(events) != 1 || events[0]["event"] != "upload_session_purged" || events[0]["sessions"] != float64(1) {
		t.Fatalf("audit = %v", events)
	}
}

func TestPurgeSessionRemovalFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes read-only directories")
	}
	root := t.TempDir()
	s := core.NewRegistry(root)
	a, auditPath := testutil.TempAudit(t)
	s.Audit = a
	locked := filepath.Join(s.Layout.UploadSessionsDir(), "LOCKED")
	testutil.WriteFile(t, filepath.Join(locked, "data"), "x")
	if err := os.Chmod(locked, 0o500); err != nil { // its files cannot be removed
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	testutil.Age(t, locked, 48*time.Hour)

	regfs.PurgeStaleUploads(s, 24*time.Hour, 24*time.Hour, time.Now())

	if _, err := os.Stat(filepath.Join(locked, "data")); err != nil {
		t.Fatal("locked session removed")
	}
	if events := testutil.ReadAudit(t, auditPath); len(events) != 0 {
		t.Fatalf("audit = %v", events)
	}
}

func TestRunPurgerPurgesAgain(t *testing.T) {
	root := t.TempDir()
	s := core.NewRegistry(root)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		regfs.RunPurger(ctx, s, time.Hour, 20*time.Millisecond) // a pass every 10 ms
		close(done)
	}()
	// A session that expires after the first pass: the ticker removes it.
	session := filepath.Join(s.Layout.UploadSessionsDir(), "OLD")
	testutil.WriteFile(t, filepath.Join(session, "data"), "x")
	testutil.Age(t, session, time.Minute)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(session); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("session not purged by the ticker")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
}
