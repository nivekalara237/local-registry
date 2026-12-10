package endpoints

import (
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/core"
)

func TestSessionStateDuringCompletion(t *testing.T) {
	state := newSessionRegistry().state("id")
	if err := state.beginPart(1); err != nil {
		t.Fatal(err)
	}
	if err := state.beginCompletion(); err == nil || !strings.Contains(err.Error(), "part 1 is being uploaded") {
		t.Fatalf("completion while part 1 is received = %v", err)
	}
	state.endPart(1)
	if err := state.beginCompletion(); err != nil {
		t.Fatal(err)
	}
	// While completing: no part, no second completion, no abort.
	if err := state.beginPart(2); err == nil || !strings.Contains(err.Error(), "being completed") {
		t.Fatalf("part during the completion = %v", err)
	}
	if err := state.beginCompletion(); err == nil {
		t.Fatal("second completion accepted")
	}
	if !state.isCompleting() {
		t.Fatal("not completing")
	}
	state.endCompletion() // a failed completion reopens the session
	if err := state.beginPart(2); err != nil {
		t.Fatalf("part after a failed completion = %v", err)
	}
}

func TestSessionRegistryForgets(t *testing.T) {
	registry := newSessionRegistry()
	first := registry.state("id")
	if registry.state("id") != first {
		t.Fatal("state not kept")
	}
	registry.forget("id")
	if registry.state("id") == first {
		t.Fatal("state not forgotten")
	}
}

func TestPartHelpers(t *testing.T) {
	session := &uploadSession{FileSize: 250, PartSize: 100, PartsCount: 3}
	for number, want := range map[int][2]int64{1: {0, 100}, 2: {100, 100}, 3: {200, 50}} {
		if offset, size := session.partBounds(number); offset != want[0] || size != want[1] {
			t.Errorf("partBounds(%d) = %d, %d", number, offset, size)
		}
	}
	if got := partSizeFor(1<<20, 64<<10); got != 64<<10 {
		t.Errorf("small file: part %d", got)
	}
	if got := partSizeFor(100<<30, 64<<20); got != 64<<20 {
		t.Errorf("100 GiB in parts of 64 MiB: part %d", got)
	}
	if got := partSizeFor(1<<40, 64<<20); got != 105<<20 { // 1 TiB / 10000 = 104.9 MiB, rounded up
		t.Errorf("1 TiB: part %d", got)
	}
	numbers := make([]int, 60)
	for i := range numbers {
		numbers[i] = i + 1
	}
	if got := formatPartNumbers(numbers); !strings.HasSuffix(got, "49, 50 and 10 more") {
		t.Errorf("formatPartNumbers = %q", got)
	}
	if missing := missingParts(session, []uploadedPart{{Number: 2}}); len(missing) != 2 || missing[0] != 1 || missing[1] != 3 {
		t.Errorf("missingParts = %v", missing)
	}
	if !validSha256(strings.Repeat("ab", 32)) || validSha256("ab") || validSha256(strings.Repeat("zz", 32)) {
		t.Error("validSha256")
	}
}

func TestUploadedPartsIgnoresBrokenMarkers(t *testing.T) {
	dir := t.TempDir()
	parts := filepath.Join(dir, sessionPartsName)
	if err := os.MkdirAll(filepath.Join(parts, "7"), 0o755); err != nil { // a directory, not a marker
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"2":        strings.Repeat("ab", 32) + " 100\n",
		"1":        strings.Repeat("cd", 32) + " 100\n",
		"3":        "garbage",
		".tmp-123": "being written",
	} {
		if err := os.WriteFile(filepath.Join(parts, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := uploadedParts(dir)
	if err != nil || len(got) != 2 || got[0].Number != 1 || got[1].Number != 2 || got[1].Size != 100 {
		t.Fatalf("uploadedParts = %+v, %v", got, err)
	}
	if _, err := uploadedParts(filepath.Join(dir, "none")); err == nil {
		t.Fatal("uploadedParts of a missing session")
	}
}

// testUploader is an uploader of sessions on a fresh registry, without routes.
func testUploader(t *testing.T) *uploader {
	return &uploader{reg: core.NewRegistry(t.TempDir()), cfg: UploadConfig{SessionTTL: time.Hour, MinFreeSpace: -1}, sessions: newSessionRegistry()}
}

func TestCreateSessionErrors(t *testing.T) {
	u := testUploader(t)
	if count, err := u.openSessionsCount(); count != 0 || err != nil {
		t.Fatalf("no sessions directory: %d, %v", count, err)
	}
	// A negative size cannot be truncated: nothing is left behind.
	if err := u.createSession(&uploadSession{UploadID: "NEGATIVE", FileSize: -1}); err == nil {
		t.Fatal("negative size accepted")
	}
	if _, err := os.Stat(u.sessionDir("NEGATIVE")); !os.IsNotExist(err) {
		t.Fatal("failed session left on disk")
	}
	// The same id twice: data already exists.
	if err := u.createSession(&uploadSession{UploadID: "TWICE", FileSize: 10}); err != nil {
		t.Fatal(err)
	}
	if err := u.createSession(&uploadSession{UploadID: "TWICE", FileSize: 10}); err == nil {
		t.Fatal("second session with the same id accepted")
	}
	// session.json cannot be written: a non-empty directory stands in its place.
	if err := os.MkdirAll(filepath.Join(u.sessionDir("BLOCKED"), sessionFileName, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := u.createSession(&uploadSession{UploadID: "BLOCKED", FileSize: 10}); err == nil {
		t.Fatal("session.json written over a directory")
	}
	if _, err := os.Stat(u.sessionDir("BLOCKED")); !os.IsNotExist(err) {
		t.Fatal("failed session left on disk")
	}
	// The sessions directory is a file.
	other := testUploader(t)
	if err := os.MkdirAll(filepath.Dir(other.reg.Layout.UploadSessionsDir()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other.reg.Layout.UploadSessionsDir(), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := other.createSession(&uploadSession{UploadID: "ID", FileSize: 10}); err == nil {
		t.Fatal("session created under a file")
	}
	if err := writeFileAtomic(filepath.Join(t.TempDir(), "missing", "file"), nil); err == nil {
		t.Fatal("file written in a missing directory")
	}
}

func TestLoadSessionErrors(t *testing.T) {
	u := testUploader(t)
	dir := u.sessionDir("BROKEN")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sessionFileName), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := u.loadSession("BROKEN", "p", "v"); err == nil || errors.Is(err, errNoSession) {
		t.Fatalf("broken session.json = %v", err)
	}
	// session.json is a directory: unreadable, but not missing.
	if err := os.MkdirAll(filepath.Join(u.sessionDir("DIR"), sessionFileName), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := u.loadSession("DIR", "p", "v"); err == nil || errors.Is(err, errNoSession) {
		t.Fatalf("session.json directory = %v", err)
	}
}

func TestExpiresAt(t *testing.T) {
	u := testUploader(t)
	if u.expiresAt(u.sessionDir("MISSING")) != nil {
		t.Error("expiry of a missing session")
	}
	dir := t.TempDir()
	if at := u.expiresAt(dir); at == nil || at.Before(time.Now().Add(59*time.Minute)) {
		t.Errorf("expiry = %v", at)
	}
	u.cfg.SessionTTL = 0
	if u.expiresAt(dir) != nil {
		t.Error("expiry without a session ttl")
	}
}

// sessionRequest is a request to a session route of u, with its path values set.
func sessionRequest(method, uploadID string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, "/p/artifacts/v/uploads/"+uploadID, body)
	r.SetPathValue("product", "p")
	r.SetPathValue("version", "v")
	r.SetPathValue("id", uploadID)
	return r
}

func TestAbortDuringCompletion(t *testing.T) {
	u := testUploader(t)
	if err := u.createSession(&uploadSession{UploadID: "ID", Product: "p", Version: "v", FileSize: 10, PartSize: 10, PartsCount: 1}); err != nil {
		t.Fatal(err)
	}
	if err := u.sessions.state("ID").beginCompletion(); err != nil {
		t.Fatal(err)
	}
	if _, err := u.abortSession(sessionRequest("DELETE", "ID", nil)); err == nil || !strings.Contains(err.Error(), "being completed") {
		t.Fatalf("abort during the completion = %v", err)
	}
	if _, err := os.Stat(u.sessionDir("ID")); err != nil {
		t.Fatal("session removed during its completion")
	}
}

func TestPartWithoutFreeSpace(t *testing.T) {
	u := testUploader(t)
	if err := u.createSession(&uploadSession{UploadID: "ID", Product: "p", Version: "v", FileSize: 10, PartSize: 10, PartsCount: 1}); err != nil {
		t.Fatal(err)
	}
	u.cfg.MinFreeSpace = math.MaxInt64 / 2 // the disk filled up since the opening
	r := sessionRequest("PUT", "ID", strings.NewReader("0123456789"))
	r.SetPathValue("number", "1")
	r.Header.Set("X-Checksum-Sha256", strings.Repeat("ab", 32))
	if _, err := u.putPart(httptest.NewRecorder(), r); err == nil || !strings.Contains(err.Error(), "free disk space") {
		t.Fatalf("part without free space = %v", err)
	}
}
