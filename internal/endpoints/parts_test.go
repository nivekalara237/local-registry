package endpoints_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nivekalara237/local-registry/internal/core"
	"github.com/nivekalara237/local-registry/internal/endpoints"
	"github.com/nivekalara237/local-registry/internal/storage"
	"github.com/nivekalara237/local-registry/internal/testutil"
)

// testPartSize keeps the sessions of the tests small and fast.
const testPartSize = 64 << 10

// sessionFile is a file of 3 whole parts and a last one of 1000 bytes.
var sessionFile = bytes.Repeat([]byte("0123456789abcdef"), 3*testPartSize/16+1000/16) // 1000/16 = 62: 992 bytes

// sessionServer serves the upload routes with small parts, on a registry with plenty of free space.
func sessionServer(t *testing.T, cfg endpoints.UploadConfig) (string, *core.Registry) {
	t.Helper()
	root, reg := testutil.NewRegistry(t)
	cfg.Token = testutil.TestToken
	if cfg.PartSize == 0 {
		cfg.PartSize = testPartSize
	}
	endpoints.AddUploadRoutes(reg, cfg)
	return root, reg
}

// sessionInfo is the answer of the opening of a session, and of its status.
type sessionInfo struct {
	UploadID   string    `json:"upload_id"`
	Name       string    `json:"name"`
	Size       int64     `json:"size"`
	PartSize   int64     `json:"part_size"`
	PartsCount int       `json:"parts_count"`
	ExpiresAt  time.Time `json:"expires_at"`
	Parts      []struct {
		Number int    `json:"number"`
		Size   int64  `json:"size"`
		Sha256 string `json:"sha256"`
	} `json:"parts"`
}

const sessionsURL = "/gitlab/artifacts/v1/uploads"

// openSession opens a session for name of size bytes and returns its answer, failing the test
// unless the status is want.
func openSession(t *testing.T, h http.Handler, name string, size int64, want int) (sessionInfo, string) {
	t.Helper()
	rec, res := testutil.Do(t, h, testutil.Call{Method: "POST", Target: sessionsURL, Token: testutil.TestToken,
		Body: fmt.Sprintf(`{"name":%q,"size":%d}`, name, size)})
	if rec.Code != want {
		t.Fatalf("open %s (%d bytes): %d %s, want %d", name, size, rec.Code, rec.Body, want)
	}
	var info sessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	msg, _ := res["error"].(string)
	return info, msg
}

// partOf is part number (from 1) of data, cut in parts of partSize bytes.
func partOf(data []byte, partSize int64, number int) []byte {
	start := int64(number-1) * partSize
	return data[start:min(start+partSize, int64(len(data)))]
}

// sendPart sends body as part number of the session uploadID, with sha256 as its checksum.
func sendPart(h http.Handler, uploadID string, number int, body []byte, sha256 string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("PUT", fmt.Sprintf("%s/%s/parts/%d", sessionsURL, uploadID, number), bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testutil.TestToken)
	if sha256 != "" {
		req.Header.Set("X-Checksum-Sha256", sha256)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// sendAllParts sends every part of data to the session, in reverse order and in parallel.
func sendAllParts(t *testing.T, h http.Handler, info sessionInfo, data []byte) {
	t.Helper()
	var wg sync.WaitGroup
	codes := make([]int, info.PartsCount+1)
	for number := info.PartsCount; number >= 1; number-- {
		wg.Go(func() {
			part := partOf(data, info.PartSize, number)
			codes[number] = sendPart(h, info.UploadID, number, part, testutil.Sha(string(part))).Code
		})
	}
	wg.Wait()
	for number := 1; number <= info.PartsCount; number++ {
		if codes[number] != http.StatusOK {
			t.Fatalf("part %d: %d", number, codes[number])
		}
	}
}

// completeSession completes the session with sha256 as the checksum of the whole file.
func completeSession(t *testing.T, h http.Handler, uploadID, sha256 string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	return testutil.Do(t, h, testutil.Call{Method: "POST", Target: sessionsURL + "/" + uploadID + "/complete",
		Token: testutil.TestToken, Body: fmt.Sprintf(`{"sha256":%q}`, sha256)})
}

// sessionStatus reads the status of the session.
func sessionStatus(t *testing.T, h http.Handler, uploadID string) (int, sessionInfo) {
	t.Helper()
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: sessionsURL + "/" + uploadID, Token: testutil.TestToken})
	var info sessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	return rec.Code, info
}

func TestSessionUploadAndPublish(t *testing.T) {
	root, reg := sessionServer(t, endpoints.UploadConfig{})
	auditLog, auditPath := testutil.TempAudit(t)
	reg.Audit = auditLog
	h := reg.Mux

	info, _ := openSession(t, h, "model.safetensors", int64(len(sessionFile)), http.StatusCreated)
	if info.PartSize != testPartSize || info.PartsCount != 4 || info.Size != int64(len(sessionFile)) || info.ExpiresAt.IsZero() {
		t.Fatalf("session = %+v", info)
	}
	sendAllParts(t, h, info, sessionFile)
	if code, status := sessionStatus(t, h, info.UploadID); code != http.StatusOK || len(status.Parts) != 4 ||
		status.Parts[0].Number != 1 || status.Parts[3].Size != int64(len(sessionFile))-3*testPartSize {
		t.Fatalf("status: %d %+v", code, status)
	}

	sum := testutil.Sha(string(sessionFile))
	rec, res := completeSession(t, h, info.UploadID, sum)
	if rec.Code != http.StatusCreated || res["name"] != "model.safetensors" || res["sha256"] != sum || res["size"] != float64(len(sessionFile)) {
		t.Fatalf("complete: %d %s", rec.Code, rec.Body)
	}
	staged, err := os.ReadFile(filepath.Join(root, "bin.local/.uploads/gitlab/v1/model.safetensors"))
	if err != nil || !bytes.Equal(staged, sessionFile) {
		t.Fatalf("staged file: %d bytes, %v", len(staged), err)
	}
	if _, err := os.Stat(filepath.Join(reg.Layout.UploadSessionsDir(), info.UploadID)); !os.IsNotExist(err) {
		t.Fatalf("the session directory is left: %v", err)
	}
	if code, _ := sessionStatus(t, h, info.UploadID); code != http.StatusNotFound {
		t.Fatalf("status of a completed session: %d", code)
	}

	// The file is then published as any other.
	testutil.Do(t, h, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v1/files/registry.yaml",
		Body: "apiVersion: local-registry/v1\n", Token: testutil.TestToken})
	testutil.PublishOK(t, h, "/gitlab/artifacts/v1/publish")
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/gitlab/artifacts/v1/files/model.safetensors"}); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), sessionFile) {
		t.Fatalf("download: %d, %d bytes", rec.Code, rec.Body.Len())
	}

	events := map[string]map[string]any{}
	for _, e := range testutil.ReadAudit(t, auditPath) {
		if e["event"] == "upload" && e["chunked"] != true {
			continue // registry.yaml, sent with PUT
		}
		events[e["event"].(string)] = e
	}
	created := events["upload_session_created"]
	if created == nil || created["upload_id"] != info.UploadID || created["parts_count"] != float64(4) || created["name"] != "model.safetensors" {
		t.Fatalf("upload_session_created = %v", created)
	}
	if up := events["upload"]; up == nil || up["chunked"] != true || up["upload_id"] != info.UploadID || up["parts_count"] != float64(4) {
		t.Fatalf("upload = %v", up)
	}
}

func TestSessionPartResent(t *testing.T) {
	_, reg := sessionServer(t, endpoints.UploadConfig{})
	h := reg.Mux
	info, _ := openSession(t, h, "model.bin", int64(len(sessionFile)), http.StatusCreated)
	part := partOf(sessionFile, info.PartSize, 1)
	for range 2 { // sending a part again is harmless
		if rec := sendPart(h, info.UploadID, 1, part, testutil.Sha(string(part))); rec.Code != http.StatusOK {
			t.Fatalf("part 1: %d %s", rec.Code, rec.Body)
		}
	}
	// Sent again with a wrong checksum: refused, and its marker is gone.
	rec := sendPart(h, info.UploadID, 1, part, testutil.Sha("other"))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "sha256 mismatch for part 1") {
		t.Fatalf("part 1 with a wrong sha256: %d %s", rec.Code, rec.Body)
	}
	if _, status := sessionStatus(t, h, info.UploadID); len(status.Parts) != 0 {
		t.Fatalf("part 1 still listed: %+v", status.Parts)
	}
}

func TestSessionPartErrors(t *testing.T) {
	_, reg := sessionServer(t, endpoints.UploadConfig{})
	h := reg.Mux
	info, _ := openSession(t, h, "model.bin", int64(len(sessionFile)), http.StatusCreated)
	whole := partOf(sessionFile, info.PartSize, 1)
	last := partOf(sessionFile, info.PartSize, 4)
	for _, c := range []struct {
		name   string
		number string
		body   []byte
		sha    string
		want   int
		msg    string
	}{
		{"short part", "1", whole[:100], testutil.Sha(string(whole[:100])), http.StatusBadRequest, "part 1 must be 65536 bytes, not 100"},
		{"last part of a whole size", "4", whole, testutil.Sha(string(whole)), http.StatusBadRequest, "part 4 must be 992 bytes"},
		{"part 0", "0", whole, testutil.Sha(string(whole)), http.StatusBadRequest, "part number must be between 1 and 4"},
		{"part 5", "5", last, testutil.Sha(string(last)), http.StatusBadRequest, "part number must be between 1 and 4"},
		{"not a number", "x", last, testutil.Sha(string(last)), http.StatusBadRequest, "part number"},
		{"no checksum", "4", last, "", http.StatusBadRequest, "X-Checksum-Sha256 is required"},
		{"bad checksum", "4", last, "zz", http.StatusBadRequest, "X-Checksum-Sha256 is required"},
	} {
		req := httptest.NewRequest("PUT", fmt.Sprintf("%s/%s/parts/%s", sessionsURL, info.UploadID, c.number), bytes.NewReader(c.body))
		req.Header.Set("Authorization", "Bearer "+testutil.TestToken)
		if c.sha != "" {
			req.Header.Set("X-Checksum-Sha256", c.sha)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want || !strings.Contains(rec.Body.String(), c.msg) {
			t.Errorf("%s: %d %s, want %d %q", c.name, rec.Code, rec.Body, c.want, c.msg)
		}
	}
	// A part sent without Content-Length (chunked).
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "PUT", Target: sessionsURL + "/" + info.UploadID + "/parts/4",
		Body: string(last), Token: testutil.TestToken, Chunked: true, Header: map[string]string{"X-Checksum-Sha256": testutil.Sha(string(last))}})
	if rec.Code != http.StatusLengthRequired {
		t.Fatalf("chunked part: %d %s", rec.Code, rec.Body)
	}
}

// blockingBody is a request body that sends its first byte, then waits for release.
type blockingBody struct {
	data    []byte
	started chan struct{}
	release chan struct{}
	sent    bool
}

func (b *blockingBody) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		close(b.started)
		return copy(p, b.data[:1]), nil
	}
	<-b.release
	if len(b.data) == 1 {
		return 0, io.EOF
	}
	n := copy(p, b.data[1:])
	b.data = b.data[n:]
	return n, nil
}

func TestSessionPartInFlight(t *testing.T) {
	_, reg := sessionServer(t, endpoints.UploadConfig{})
	h := reg.Mux
	info, _ := openSession(t, h, "model.bin", int64(len(sessionFile)), http.StatusCreated)
	part := partOf(sessionFile, info.PartSize, 1)

	body := &blockingBody{data: bytes.Clone(part), started: make(chan struct{}), release: make(chan struct{})}
	req := httptest.NewRequest("PUT", fmt.Sprintf("%s/%s/parts/1", sessionsURL, info.UploadID), body)
	req.ContentLength = int64(len(part))
	req.Header.Set("Authorization", "Bearer "+testutil.TestToken)
	req.Header.Set("X-Checksum-Sha256", testutil.Sha(string(part)))
	first := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { h.ServeHTTP(first, req); close(done) }()
	<-body.started

	// The same part, and a completion, while part 1 is being received.
	if rec := sendPart(h, info.UploadID, 1, part, testutil.Sha(string(part))); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "part 1 is being uploaded") {
		t.Fatalf("same part twice: %d %s", rec.Code, rec.Body)
	}
	if rec, _ := completeSession(t, h, info.UploadID, testutil.Sha(string(sessionFile))); rec.Code != http.StatusConflict {
		t.Fatalf("complete while a part is received: %d %s", rec.Code, rec.Body)
	}
	if code, status := sessionStatus(t, h, info.UploadID); code != http.StatusOK || len(status.Parts) != 0 {
		t.Fatalf("a part being received is listed: %+v", status.Parts)
	}
	close(body.release)
	<-done
	if first.Code != http.StatusOK {
		t.Fatalf("first part: %d %s", first.Code, first.Body)
	}
}

func TestSessionCompleteErrors(t *testing.T) {
	_, reg := sessionServer(t, endpoints.UploadConfig{})
	h := reg.Mux
	info, _ := openSession(t, h, "model.bin", int64(len(sessionFile)), http.StatusCreated)
	part := partOf(sessionFile, info.PartSize, 1)
	sendPart(h, info.UploadID, 1, part, testutil.Sha(string(part)))

	sum := testutil.Sha(string(sessionFile))
	if rec, res := completeSession(t, h, info.UploadID, sum); rec.Code != http.StatusUnprocessableEntity || res["error"] != "missing parts: 2, 3, 4" {
		t.Fatalf("complete with missing parts: %d %s", rec.Code, rec.Body)
	}
	if rec, _ := completeSession(t, h, info.UploadID, "not-a-sha"); rec.Code != http.StatusBadRequest {
		t.Fatalf("complete without a sha256: %d", rec.Code)
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: sessionsURL + "/" + info.UploadID + "/complete", Token: testutil.TestToken, Body: "{"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("complete with an invalid body: %d", rec.Code)
	}
	sendAllParts(t, h, info, sessionFile)
	// A wrong checksum of the whole file: refused, and the session is kept.
	rec, res := completeSession(t, h, info.UploadID, testutil.Sha("other"))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(res["error"].(string), "sha256 mismatch: got "+sum) {
		t.Fatalf("complete with a wrong sha256: %d %s", rec.Code, rec.Body)
	}
	if code, status := sessionStatus(t, h, info.UploadID); code != http.StatusOK || len(status.Parts) != 4 {
		t.Fatalf("session after a wrong sha256: %d %+v", code, status)
	}
	if rec, _ := completeSession(t, h, info.UploadID, sum); rec.Code != http.StatusCreated {
		t.Fatalf("complete after the fix: %d %s", rec.Code, rec.Body)
	}
}

func TestSessionOpenRefusals(t *testing.T) {
	_, reg := sessionServer(t, endpoints.UploadConfig{MaxChunkedFileSize: 1 << 20, MaxVersionSize: 512 << 10})
	h := reg.Mux
	for _, c := range []struct {
		body string
		want int
		msg  string
	}{
		{`{"name":"registry.yaml","size":10}`, http.StatusUnprocessableEntity, "registry.yaml is sent with PUT"},
		{`{"name":"artifacts.json","size":10}`, http.StatusUnprocessableEntity, "artifacts.json is sent with PUT"},
		{`{"name":"release.json","size":10}`, http.StatusBadRequest, "release.json is reserved"},
		{`{"name":"../x","size":10}`, http.StatusBadRequest, "invalid file name"},
		{`{"name":"m.bin","size":0}`, http.StatusBadRequest, "size must be positive"},
		{`{"name":"m.bin","size":2097152}`, http.StatusRequestEntityTooLarge, "file exceeds 1048576 bytes"},
		{`{"name":"m.bin","size":600000}`, http.StatusRequestEntityTooLarge, "staging quota"},
		{`{"name":`, http.StatusBadRequest, "invalid JSON body"},
	} {
		rec, res := testutil.Do(t, h, testutil.Call{Method: "POST", Target: sessionsURL, Token: testutil.TestToken, Body: c.body})
		if msg, _ := res["error"].(string); rec.Code != c.want || !strings.Contains(msg, c.msg) {
			t.Errorf("%s: %d %q, want %d %q", c.body, rec.Code, msg, c.want, c.msg)
		}
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: "/products/artifacts/v1/uploads", Token: testutil.TestToken, Body: `{"name":"m.bin","size":1}`}); rec.Code != http.StatusBadRequest {
		t.Fatalf("reserved product: %d", rec.Code)
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: "/capabilities/artifacts/v1/uploads", Token: testutil.TestToken, Body: `{"name":"m.bin","size":1}`}); rec.Code != http.StatusBadRequest {
		t.Fatalf("product named capabilities: %d", rec.Code)
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "POST", Target: sessionsURL, Body: `{"name":"m.bin","size":1}`}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", rec.Code)
	}

	// Free space and staging full.
	testutil.StubFreeSpace(t, 10, true)
	if _, msg := openSession(t, h, "m.bin", 1000, http.StatusInsufficientStorage); !strings.Contains(msg, "free disk space") {
		t.Fatalf("no free space: %q", msg)
	}
	testutil.StubFreeSpace(t, 1<<40, true)
	_, full := sessionServer(t, endpoints.UploadConfig{MaxStagingSize: 100})
	openSession(t, full.Mux, "m.bin", 1000, http.StatusInsufficientStorage)
	_, files := sessionServer(t, endpoints.UploadConfig{MaxVersionFiles: 1})
	testutil.Do(t, files.Mux, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v1/files/a", Body: "a", Token: testutil.TestToken})
	openSession(t, files.Mux, "m.bin", 1000, http.StatusUnprocessableEntity)
}

func TestSessionQuotaAndPublicationAtCompletion(t *testing.T) {
	size := int64(len(sessionFile))
	_, reg := sessionServer(t, endpoints.UploadConfig{MaxVersionSize: size + 10})
	h := reg.Mux
	info, _ := openSession(t, h, "model.bin", size, http.StatusCreated)
	sendAllParts(t, h, info, sessionFile)
	// Another upload fills the version meanwhile: the completion is refused, the session kept.
	testutil.Do(t, h, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v1/files/other", Body: strings.Repeat("x", 20), Token: testutil.TestToken})
	if rec, res := completeSession(t, h, info.UploadID, testutil.Sha(string(sessionFile))); rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(res["error"].(string), "staging quota") {
		t.Fatalf("complete over the quota: %d %s", rec.Code, rec.Body)
	}
	if code, _ := sessionStatus(t, h, info.UploadID); code != http.StatusOK {
		t.Fatalf("session after a refused completion: %d", code)
	}

	// The version is published meanwhile: 409.
	_, pub := sessionServer(t, endpoints.UploadConfig{})
	info, _ = openSession(t, pub.Mux, "model.bin", size, http.StatusCreated)
	sendAllParts(t, pub.Mux, info, sessionFile)
	testutil.Do(t, pub.Mux, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v1/files/registry.yaml", Body: "apiVersion: local-registry/v1\n", Token: testutil.TestToken})
	testutil.Do(t, pub.Mux, testutil.Call{Method: "PUT", Target: "/gitlab/artifacts/v1/files/tool.tar.gz", Body: "tool", Token: testutil.TestToken})
	testutil.PublishOK(t, pub.Mux, "/gitlab/artifacts/v1/publish")
	if rec, _ := completeSession(t, pub.Mux, info.UploadID, testutil.Sha(string(sessionFile))); rec.Code != http.StatusConflict {
		t.Fatalf("complete after the publication: %d %s", rec.Code, rec.Body)
	}
	openSession(t, pub.Mux, "late.bin", 10, http.StatusConflict)
}

func TestSessionOwnership(t *testing.T) {
	_, reg := sessionServer(t, endpoints.UploadConfig{})
	h := reg.Mux
	info, _ := openSession(t, h, "model.bin", 10, http.StatusCreated)
	for _, target := range []string{
		"/gitlab/artifacts/v2/uploads/" + info.UploadID, // another version
		"/github/artifacts/v1/uploads/" + info.UploadID, // another product
		sessionsURL + "/%2e%2e",                         // an invalid id
		sessionsURL + "/UNKNOWN",                        // no such session
	} {
		if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: target, Token: testutil.TestToken}); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d", target, rec.Code)
		}
	}
	if rec, _ := testutil.Do(t, h, testutil.Call{Method: "GET", Target: sessionsURL + "/" + info.UploadID}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("status without a token: %d", rec.Code)
	}
}

func TestSessionLimitAndAbort(t *testing.T) {
	_, reg := sessionServer(t, endpoints.UploadConfig{MaxOpenSessions: 2})
	auditLog, auditPath := testutil.TempAudit(t)
	reg.Audit = auditLog
	h := reg.Mux
	first, _ := openSession(t, h, "a.bin", 10, http.StatusCreated)
	openSession(t, h, "b.bin", 10, http.StatusCreated)
	if _, msg := openSession(t, h, "c.bin", 10, http.StatusTooManyRequests); msg != "too many upload sessions in progress" {
		t.Fatalf("third session: %q", msg)
	}
	rec, _ := testutil.Do(t, h, testutil.Call{Method: "DELETE", Target: sessionsURL + "/" + first.UploadID, Token: testutil.TestToken})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("abort: %d %s", rec.Code, rec.Body)
	}
	if code, _ := sessionStatus(t, h, first.UploadID); code != http.StatusNotFound {
		t.Fatalf("status of an aborted session: %d", code)
	}
	openSession(t, h, "c.bin", 10, http.StatusCreated) // a place is free again
	var aborted bool
	for _, e := range testutil.ReadAudit(t, auditPath) {
		aborted = aborted || (e["event"] == "upload_session_aborted" && e["upload_id"] == first.UploadID && e["name"] == "a.bin")
	}
	if !aborted {
		t.Fatal("no upload_session_aborted event")
	}
}

func TestSessionResumesAfterRestart(t *testing.T) {
	root, reg := sessionServer(t, endpoints.UploadConfig{})
	info, _ := openSession(t, reg.Mux, "model.bin", int64(len(sessionFile)), http.StatusCreated)
	part := partOf(sessionFile, info.PartSize, 2)
	sendPart(reg.Mux, info.UploadID, 2, part, testutil.Sha(string(part)))

	// A new server on the same asset path: the session is read back from the disk.
	restarted := core.NewRegistry(root)
	endpoints.AddUploadRoutes(restarted, endpoints.UploadConfig{Token: testutil.TestToken, PartSize: testPartSize})
	h := restarted.Mux
	if code, status := sessionStatus(t, h, info.UploadID); code != http.StatusOK || len(status.Parts) != 1 || status.Parts[0].Number != 2 {
		t.Fatalf("status after a restart: %d %+v", code, status)
	}
	for _, number := range []int{1, 3, 4} {
		part := partOf(sessionFile, info.PartSize, number)
		if rec := sendPart(h, info.UploadID, number, part, testutil.Sha(string(part))); rec.Code != http.StatusOK {
			t.Fatalf("part %d after a restart: %d", number, rec.Code)
		}
	}
	if rec, _ := completeSession(t, h, info.UploadID, testutil.Sha(string(sessionFile))); rec.Code != http.StatusCreated {
		t.Fatalf("complete after a restart: %d %s", rec.Code, rec.Body)
	}
}

func TestSessionToObjectStore(t *testing.T) {
	root, reg := testutil.NewRegistry(t)
	store := objectStore{storage.NewDisk(t.TempDir())}
	reg.Layout = core.NewLayoutWith(root, store, store)
	endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{Token: testutil.TestToken, PartSize: testPartSize})
	h := reg.Mux
	info, _ := openSession(t, h, "model.bin", int64(len(sessionFile)), http.StatusCreated)
	sendAllParts(t, h, info, sessionFile)
	if rec, _ := completeSession(t, h, info.UploadID, testutil.Sha(string(sessionFile))); rec.Code != http.StatusCreated {
		t.Fatalf("complete: %d %s", rec.Code, rec.Body)
	}
	got, err := store.Get(t.Context(), "bin.local/.uploads/gitlab/v1/model.bin")
	if err != nil || !bytes.Equal(got, sessionFile) {
		t.Fatalf("staged in the object store: %d bytes, %v", len(got), err)
	}
}

func TestCapabilities(t *testing.T) {
	_, reg := sessionServer(t, endpoints.UploadConfig{MaxFileSize: 1 << 20})
	rec, res := testutil.Do(t, reg.Mux, testutil.Call{Method: "GET", Target: "/capabilities"})
	uploads, _ := res["uploads"].(map[string]any)
	downloads, _ := res["downloads"].(map[string]any)
	if rec.Code != http.StatusOK || uploads["sessions"] != true || uploads["part_size"] != float64(testPartSize) ||
		uploads["max_parts"] != float64(10000) || uploads["max_file_size"] != float64(endpoints.DefaultMaxChunkedFileSize) ||
		uploads["max_simple_file_size"] != float64(1<<20) || downloads["ranges"] != true || downloads["mode"] != "proxy" {
		t.Fatalf("capabilities: %d %s", rec.Code, rec.Body)
	}

	// Without a token, uploads are disabled; with signed downloads, the mode is redirect.
	root, off := testutil.NewRegistry(t)
	store := signingStore{objectStore{storage.NewDisk(t.TempDir())}}
	off.Layout = core.NewLayoutWith(root, store, store).WithSignedDownloads(5 * time.Minute)
	endpoints.AddUploadRoutes(off, endpoints.UploadConfig{})
	_, res = testutil.Do(t, off.Mux, testutil.Call{Method: "GET", Target: "/capabilities"})
	uploads, _ = res["uploads"].(map[string]any)
	downloads, _ = res["downloads"].(map[string]any)
	if uploads["sessions"] != false || downloads["mode"] != "redirect" {
		t.Fatalf("capabilities without a token: %v", res)
	}
}

func TestSessionPartSizeGrowsForHugeFiles(t *testing.T) {
	_, reg := sessionServer(t, endpoints.UploadConfig{PartSize: 1 << 20, MaxChunkedFileSize: 1 << 40, MaxVersionSize: -1, MaxStagingSize: -1})
	// 20 GiB in parts of 1 MiB would be 20480 parts: the part grows to keep at most 10000.
	info, _ := openSession(t, reg.Mux, "huge.bin", 20<<30, http.StatusCreated)
	if info.PartSize != 3<<20 || info.PartsCount != 6827 {
		t.Fatalf("part size %d, %d parts", info.PartSize, info.PartsCount)
	}
}

func TestSessionRouteRefusals(t *testing.T) {
	_, reg := sessionServer(t, endpoints.UploadConfig{})
	h := reg.Mux
	info, _ := openSession(t, h, "model.bin", 10, http.StatusCreated)
	routes := []struct{ method, suffix string }{
		{"POST", ""}, // open
		{"PUT", "/ID/parts/1"},
		{"GET", "/ID"},
		{"POST", "/ID/complete"},
		{"DELETE", "/ID"},
	}
	for _, route := range routes {
		suffix := strings.ReplaceAll(route.suffix, "ID", info.UploadID)
		// Without a token.
		if rec, _ := testutil.Do(t, h, testutil.Call{Method: route.method, Target: sessionsURL + suffix}); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a token: %d", route.method, suffix, rec.Code)
		}
		// An invalid version.
		target := "/gitlab/artifacts/latest/uploads" + suffix
		if rec, _ := testutil.Do(t, h, testutil.Call{Method: route.method, Target: target, Token: testutil.TestToken}); rec.Code != http.StatusBadRequest {
			t.Errorf("%s %s: %d", route.method, target, rec.Code)
		}
		if route.suffix == "" {
			continue
		}
		// No such session.
		target = sessionsURL + strings.ReplaceAll(route.suffix, "ID", "UNKNOWN")
		if rec, _ := testutil.Do(t, h, testutil.Call{Method: route.method, Target: target, Token: testutil.TestToken, Body: "{}"}); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: %d", route.method, target, rec.Code)
		}
	}
}

// failingBody fails after its first read, as a client cut midway.
type failingBody struct{ sent bool }

func (b *failingBody) Read(p []byte) (int, error) {
	if b.sent {
		return 0, io.ErrUnexpectedEOF
	}
	b.sent = true
	return copy(p, "abc"), nil
}

func TestSessionPartBodyErrors(t *testing.T) {
	_, reg := sessionServer(t, endpoints.UploadConfig{})
	h := reg.Mux
	info, _ := openSession(t, h, "model.bin", 10, http.StatusCreated)
	sum := testutil.Sha("0123456789")
	for _, c := range []struct {
		name string
		body io.Reader
		want int
	}{
		{"longer than Content-Length", strings.NewReader("0123456789 and more"), http.StatusBadRequest},
		{"shorter than Content-Length", strings.NewReader("01234"), http.StatusBadRequest},
		{"cut midway", &failingBody{}, http.StatusInternalServerError},
	} {
		req := httptest.NewRequest("PUT", sessionsURL+"/"+info.UploadID+"/parts/1", c.body)
		req.ContentLength = 10 // what the client announced
		req.Header.Set("Authorization", "Bearer "+testutil.TestToken)
		req.Header.Set("X-Checksum-Sha256", sum)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
	if _, status := sessionStatus(t, h, info.UploadID); len(status.Parts) != 0 {
		t.Fatalf("a failed part is listed: %+v", status.Parts)
	}
}

func TestSessionDiskErrors(t *testing.T) {
	_, reg := sessionServer(t, endpoints.UploadConfig{})
	h := reg.Mux
	part := partOf(sessionFile, testPartSize, 1)
	partSha := testutil.Sha(string(part))
	open := func() (sessionInfo, string) {
		info, _ := openSession(t, h, "model.bin", int64(len(sessionFile)), http.StatusCreated)
		return info, filepath.Join(reg.Layout.UploadSessionsDir(), info.UploadID)
	}
	mustDo := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// The marker of the part cannot be removed: a non-empty directory stands in its place.
	info, dir := open()
	mustDo(os.MkdirAll(filepath.Join(dir, "parts", "1", "x"), 0o755))
	if rec := sendPart(h, info.UploadID, 1, part, partSha); rec.Code != http.StatusInternalServerError {
		t.Errorf("part over a directory marker: %d", rec.Code)
	}

	// The file being assembled is gone. A missing file answers 404, as everywhere (core.WriteError).
	info, dir = open()
	mustDo(os.Remove(filepath.Join(dir, "data")))
	if rec := sendPart(h, info.UploadID, 1, part, partSha); rec.Code != http.StatusNotFound {
		t.Errorf("part without its data file: %d", rec.Code)
	}
	if rec, _ := completeSession(t, h, info.UploadID, testutil.Sha(string(sessionFile))); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("complete with missing parts and no data file: %d", rec.Code)
	}

	// The parts directory is gone: no marker can be written nor listed.
	info, dir = open()
	mustDo(os.RemoveAll(filepath.Join(dir, "parts")))
	if rec := sendPart(h, info.UploadID, 1, part, partSha); rec.Code != http.StatusNotFound {
		t.Errorf("part without its parts directory: %d", rec.Code)
	}
	if code, _ := sessionStatus(t, h, info.UploadID); code != http.StatusNotFound {
		t.Errorf("status without its parts directory: %d", code)
	}
	if rec, _ := completeSession(t, h, info.UploadID, testutil.Sha(string(sessionFile))); rec.Code != http.StatusNotFound {
		t.Errorf("complete without its parts directory: %d", rec.Code)
	}

	// Every part arrived, then the data file is lost before the completion.
	info, dir = open()
	sendAllParts(t, h, info, sessionFile)
	mustDo(os.Remove(filepath.Join(dir, "data")))
	if rec, _ := completeSession(t, h, info.UploadID, testutil.Sha(string(sessionFile))); rec.Code != http.StatusNotFound {
		t.Errorf("complete without its data file: %d", rec.Code)
	}

	// The sessions directory cannot be created: a file is in its place.
	mustDo(os.RemoveAll(reg.Layout.UploadSessionsDir()))
	mustDo(os.WriteFile(reg.Layout.UploadSessionsDir(), nil, 0o644))
	openSession(t, h, "model.bin", 10, http.StatusInternalServerError)
}
