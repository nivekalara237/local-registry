package endpoints

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/auth/oidc"
	"github.com/nivekalara237/local-registry/internal/core"
	regfs "github.com/nivekalara237/local-registry/internal/fs"
	"github.com/nivekalara237/local-registry/internal/progress"
)

// Upload sessions send a large file in parts, in parallel and in any order, and resume after a
// cut: the client opens a session, sends the parts it misses, then completes the session. The
// file is assembled in place (each part is written at its offset), checked against the sha256
// the client gives at completion, then staged as PUT …/files/{name} stages a file (stageFile).
//
//	GET    /capabilities                                         what the server supports
//	POST   /{product}/artifacts/{version}/uploads                open a session
//	PUT    /{product}/artifacts/{version}/uploads/{id}/parts/{n} send part n
//	GET    /{product}/artifacts/{version}/uploads/{id}           parts received so far
//	POST   /{product}/artifacts/{version}/uploads/{id}/complete  check the file and stage it
//	DELETE /{product}/artifacts/{version}/uploads/{id}           abandon the session
//
// On disk, each session is a directory of Layout.UploadSessionsDir:
//
//	<id>/session.json  the session, written once
//	<id>/data          the file, created at its final size and filled part by part
//	<id>/parts/<n>     "<sha256> <size>": part n was received whole and checked
//
// A part marker is the only record of the progress: parts written in parallel never share a file.

const (
	// DefaultPartSize is the part size of an upload session when UploadConfig.PartSize is not set.
	DefaultPartSize int64 = 64 << 20
	// DefaultMaxChunkedFileSize caps a file sent by session when UploadConfig.MaxChunkedFileSize is not set.
	DefaultMaxChunkedFileSize int64 = 1 << 40
	// DefaultMaxOpenSessions caps the open sessions when UploadConfig.MaxOpenSessions is not set.
	DefaultMaxOpenSessions = 32

	// maxPartsPerSession bounds the parts of a session, as S3 bounds those of a multipart upload.
	maxPartsPerSession = 10000
	// sessionRequestLimit bounds the JSON body of the session routes.
	sessionRequestLimit = 4 << 10

	sessionFileName  = "session.json"
	sessionDataName  = "data"
	sessionPartsName = "parts"
)

// uploadSession is session.json: what a session uploads, and how it is cut in parts.
type uploadSession struct {
	UploadID   string    `json:"upload_id"`
	Product    string    `json:"product"`
	Version    string    `json:"version"`
	FileName   string    `json:"name"`
	FileSize   int64     `json:"size"`
	PartSize   int64     `json:"part_size"`
	PartsCount int       `json:"parts_count"`
	CreatedAt  time.Time `json:"created_at"`
}

// partBounds is where part number (from 1) lies in the file: its offset and its size, the
// last part taking the rest.
func (session *uploadSession) partBounds(number int) (offset, size int64) {
	offset = int64(number-1) * session.PartSize
	return offset, min(session.PartSize, session.FileSize-offset)
}

// uploadedPart is a part received whole and checked, as its marker records it.
type uploadedPart struct {
	Number int    `json:"number"`
	Size   int64  `json:"size"`
	Sha256 string `json:"sha256"`
}

// sessionResponse answers the opening of a session and, with Parts, its status.
type sessionResponse struct {
	UploadID   string         `json:"upload_id"`
	FileName   string         `json:"name"`
	FileSize   int64          `json:"size"`
	PartSize   int64          `json:"part_size"`
	PartsCount int            `json:"parts_count"`
	ExpiresAt  *time.Time     `json:"expires_at,omitempty"`
	Parts      []uploadedPart `json:"parts,omitempty"`
}

// sessionState is what only memory knows of a session: the parts being received and whether
// it is being completed. It is rebuilt empty after a restart: a part that was being received
// is simply missing.
type sessionState struct {
	mu            sync.Mutex
	partsInFlight map[int]bool
	completing    bool
}

// beginPart reserves part number for one request: 409 while the session is being completed
// or while the same part is being received.
func (state *sessionState) beginPart(number int) error {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.completing {
		return core.Errorf(http.StatusConflict, "the upload session is being completed")
	}
	if state.partsInFlight[number] {
		return core.Errorf(http.StatusConflict, "part %d is being uploaded", number)
	}
	state.partsInFlight[number] = true
	return nil
}

// endPart releases part number.
func (state *sessionState) endPart(number int) {
	state.mu.Lock()
	defer state.mu.Unlock()
	delete(state.partsInFlight, number)
}

// beginCompletion marks the session as being completed: 409 when it already is, or while a
// part is being received.
func (state *sessionState) beginCompletion() error {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.completing {
		return core.Errorf(http.StatusConflict, "the upload session is being completed")
	}
	if len(state.partsInFlight) > 0 {
		return core.Errorf(http.StatusConflict, "part %d is being uploaded", slices.Min(mapsKeys(state.partsInFlight)))
	}
	state.completing = true
	return nil
}

// endCompletion reopens the session after a completion that failed.
func (state *sessionState) endCompletion() {
	state.mu.Lock()
	defer state.mu.Unlock()
	state.completing = false
}

// isCompleting reports whether the session is being completed.
func (state *sessionState) isCompleting() bool {
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.completing
}

// sessionRegistry holds the sessionState of the sessions requests touched.
type sessionRegistry struct {
	mu     sync.Mutex
	states map[string]*sessionState
	// opening serializes the openings, so that two of them cannot both pass MaxOpenSessions.
	opening sync.Mutex
}

func newSessionRegistry() *sessionRegistry {
	return &sessionRegistry{states: map[string]*sessionState{}}
}

// state returns the state of uploadID, created on first use.
func (registry *sessionRegistry) state(uploadID string) *sessionState {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	state, ok := registry.states[uploadID]
	if !ok {
		state = &sessionState{partsInFlight: map[int]bool{}}
		registry.states[uploadID] = state
	}
	return state
}

// forget drops the state of uploadID, once its session is gone.
func (registry *sessionRegistry) forget(uploadID string) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	delete(registry.states, uploadID)
}

// partSizeFor is the part size of a session for a file of fileSize bytes: configuredPartSize,
// or larger when the file would need more than maxPartsPerSession parts (then rounded up to
// the MiB).
func partSizeFor(fileSize, configuredPartSize int64) int64 {
	if smallest := ceilDiv(fileSize, maxPartsPerSession); smallest > configuredPartSize {
		return ceilDiv(smallest, 1<<20) << 20
	}
	return configuredPartSize
}

func ceilDiv(a, b int64) int64 {
	return (a + b - 1) / b
}

func mapsKeys(m map[int]bool) []int {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// sessionDir is the directory of the session uploadID.
func (s *uploader) sessionDir(uploadID string) string {
	return filepath.Join(s.reg.Layout.UploadSessionsDir(), uploadID)
}

// errNoSession answers a session that does not exist, was purged, or belongs to another
// version: the client learns nothing more.
var errNoSession = core.Errorf(http.StatusNotFound, "upload session not found")

// loadSession reads the session uploadID of product/version. An invalid id, a missing session
// and one of another version all answer errNoSession; the id is checked before any disk access.
func (s *uploader) loadSession(uploadID, product, version string) (*uploadSession, error) {
	if !core.ValidName(uploadID) {
		return nil, errNoSession
	}
	raw, err := os.ReadFile(filepath.Join(s.sessionDir(uploadID), sessionFileName))
	if errors.Is(err, fs.ErrNotExist) {
		s.sessions.forget(uploadID) // purged
		return nil, errNoSession
	}
	if err != nil {
		return nil, err
	}
	var session uploadSession
	if err := json.Unmarshal(raw, &session); err != nil {
		return nil, fmt.Errorf("upload session %s: %w", uploadID, err)
	}
	if session.Product != product || session.Version != version {
		return nil, errNoSession
	}
	return &session, nil
}

// openSessionsCount counts the session directories on disk: the purge and a restart need no
// bookkeeping in memory.
func (s *uploader) openSessionsCount() (int, error) {
	entries, err := os.ReadDir(s.reg.Layout.UploadSessionsDir())
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	count := 0
	for _, e := range entries {
		if e.IsDir() {
			count++
		}
	}
	return count, err
}

// createSession creates the directory of session: data at the final size of the file (a
// sparse file: the disk fills as parts arrive), the parts directory, then session.json.
func (s *uploader) createSession(session *uploadSession) error {
	dir := s.sessionDir(session.UploadID)
	if err := os.MkdirAll(filepath.Join(dir, sessionPartsName), 0o755); err != nil {
		return err
	}
	data, err := os.OpenFile(filepath.Join(dir, sessionDataName), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	err = data.Truncate(session.FileSize)
	if closeErr := data.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	raw, err := json.MarshalIndent(session, "", "  ")
	if err == nil {
		err = writeFileAtomic(filepath.Join(dir, sessionFileName), raw)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
	}
	return err
}

// writeFileAtomic writes data to name through a temporary file in the same directory: a
// reader sees the whole file or none.
func writeFileAtomic(name string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(name), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), name)
}

// uploadedParts reads the part markers of the session in dir, sorted by number. A marker that
// cannot be parsed is ignored: its part counts as missing.
func uploadedParts(dir string) ([]uploadedPart, error) {
	entries, err := os.ReadDir(filepath.Join(dir, sessionPartsName))
	if err != nil {
		return nil, err
	}
	var parts []uploadedPart
	for _, e := range entries {
		number, err := strconv.Atoi(e.Name())
		if err != nil || e.IsDir() {
			continue // a temporary file
		}
		raw, err := os.ReadFile(filepath.Join(dir, sessionPartsName, e.Name()))
		if err != nil {
			continue
		}
		var part uploadedPart
		if _, err := fmt.Sscanf(string(raw), "%s %d", &part.Sha256, &part.Size); err != nil {
			continue
		}
		part.Number = number
		parts = append(parts, part)
	}
	slices.SortFunc(parts, func(a, b uploadedPart) int { return a.Number - b.Number })
	return parts, nil
}

// partMarker is the marker of part number in the session directory dir.
func partMarker(dir string, number int) string {
	return filepath.Join(dir, sessionPartsName, strconv.Itoa(number))
}

// touchSession records activity on the session in dir: the purge expires sessions by the
// modification time of their directory.
func touchSession(dir string) {
	now := time.Now()
	_ = os.Chtimes(dir, now, now)
}

// validSha256 reports whether s is a hex sha256.
func validSha256(s string) bool {
	sum, err := hex.DecodeString(s)
	return err == nil && len(sum) == sha256.Size
}

// putOnlyFile reports a file the server reads or checks when it receives it: it must be sent
// with PUT …/files/{name}, never by session. They are small.
func putOnlyFile(name string) bool {
	return name == productFile || name == changelogFile || name == artifactsFile || name == metadataFile
}

// decodeSessionRequest decodes the JSON body of a session route, at most sessionRequestLimit bytes.
func decodeSessionRequest(w http.ResponseWriter, r *http.Request, into any) error {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, sessionRequestLimit)).Decode(into); err != nil {
		return core.Errorf(http.StatusBadRequest, "invalid JSON body: %v", err)
	}
	return nil
}

// expiresAt is when the session in dir expires if nothing happens, nil when sessions never do.
func (s *uploader) expiresAt(dir string) *time.Time {
	if s.cfg.SessionTTL <= 0 {
		return nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil
	}
	at := info.ModTime().Add(s.cfg.SessionTTL).UTC().Truncate(time.Second)
	return &at
}

// openSession answers POST /{product}/artifacts/{version}/uploads. Every check that can refuse
// the file runs before a byte of it is received: name, size, publication, quotas, free space
// and the number of open sessions.
func (s *uploader) openSession(w http.ResponseWriter, r *http.Request) (*sessionResponse, *uploadSession, error) {
	ctx := r.Context()
	l := s.reg.Layout
	product, version, finalKey, stagingKey, err := s.target(r)
	if err != nil {
		return nil, nil, err
	}
	var request struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	if err := decodeSessionRequest(w, r, &request); err != nil {
		return nil, nil, err
	}
	switch {
	case !core.ValidName(request.Name):
		return nil, nil, core.Errorf(http.StatusBadRequest, "invalid file name: use [A-Za-z0-9._-] only")
	case putOnlyFile(request.Name):
		return nil, nil, core.Errorf(http.StatusUnprocessableEntity, "%s is sent with PUT …/files/%s", request.Name, request.Name)
	case reservedFile(request.Name):
		return nil, nil, core.Errorf(http.StatusBadRequest, "%s is reserved: publishing writes it", request.Name)
	case request.Size <= 0:
		return nil, nil, core.Errorf(http.StatusBadRequest, "size must be positive")
	case request.Size > s.cfg.MaxChunkedFileSize:
		return nil, nil, core.Errorf(http.StatusRequestEntityTooLarge, "file exceeds %d bytes", s.cfg.MaxChunkedFileSize)
	}
	if published, err := isPublished(ctx, l.Store(), finalKey); err != nil || published {
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, errPublished(product, version)
	}
	budget, err := regfs.UploadBudget(ctx, s.cfg.limitsWithFileSize(s.cfg.MaxChunkedFileSize), l, product, version, stagingKey, request.Name)
	if err != nil {
		return nil, nil, err
	}
	if request.Size > budget.Limit {
		return nil, nil, budget.TooLarge
	}
	if err := os.MkdirAll(l.UploadSessionsDir(), 0o755); err != nil {
		return nil, nil, err
	}
	if err := regfs.CheckFreeSpace(s.cfg.MinFreeSpace, l.UploadSessionsDir(), request.Size); err != nil {
		return nil, nil, err
	}

	s.sessions.opening.Lock()
	defer s.sessions.opening.Unlock()
	open, err := s.openSessionsCount()
	if err != nil {
		return nil, nil, err
	}
	if open >= s.cfg.MaxOpenSessions {
		return nil, nil, core.Errorf(http.StatusTooManyRequests, "too many upload sessions in progress")
	}
	partSize := partSizeFor(request.Size, s.cfg.PartSize)
	session := &uploadSession{
		UploadID:   rand.Text(),
		Product:    product,
		Version:    version,
		FileName:   request.Name,
		FileSize:   request.Size,
		PartSize:   partSize,
		PartsCount: int(ceilDiv(request.Size, partSize)),
		CreatedAt:  time.Now().UTC().Truncate(time.Second),
	}
	if err := s.createSession(session); err != nil {
		return nil, nil, err
	}
	slog.DebugContext(ctx, "upload session opened", "upload_id", session.UploadID, "file", path.Join(product, version, request.Name),
		"size", request.Size, "parts", session.PartsCount)
	return s.sessionResponse(session, nil), session, nil
}

// sessionResponse describes session, with parts when given.
func (s *uploader) sessionResponse(session *uploadSession, parts []uploadedPart) *sessionResponse {
	return &sessionResponse{
		UploadID:   session.UploadID,
		FileName:   session.FileName,
		FileSize:   session.FileSize,
		PartSize:   session.PartSize,
		PartsCount: session.PartsCount,
		ExpiresAt:  s.expiresAt(s.sessionDir(session.UploadID)),
		Parts:      parts,
	}
}

// putPart answers PUT /{product}/artifacts/{version}/uploads/{id}/parts/{number}. The body is
// written straight at the offset of the part in the file being assembled; the offset and the
// size come from the session, never from the client. The marker of the part is removed first
// and written last, once the size and the sha256 match: a part sent again that fails midway
// leaves no marker over a half-rewritten range.
func (s *uploader) putPart(w http.ResponseWriter, r *http.Request) (*uploadedPart, error) {
	ctx := r.Context()
	product, version, _, _, err := s.target(r)
	if err != nil {
		return nil, err
	}
	uploadID := r.PathValue("id")
	session, err := s.loadSession(uploadID, product, version)
	if err != nil {
		return nil, err
	}
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || number < 1 || number > session.PartsCount {
		return nil, core.Errorf(http.StatusBadRequest, "part number must be between 1 and %d", session.PartsCount)
	}
	offset, partSize := session.partBounds(number)
	if r.ContentLength < 0 {
		return nil, core.Errorf(http.StatusLengthRequired, "Content-Length is required: part %d is %d bytes", number, partSize)
	}
	if r.ContentLength != partSize {
		return nil, core.Errorf(http.StatusBadRequest, "part %d must be %d bytes, not %d", number, partSize, r.ContentLength)
	}
	expectedSha256 := strings.ToLower(r.Header.Get("X-Checksum-Sha256"))
	if !validSha256(expectedSha256) {
		return nil, core.Errorf(http.StatusBadRequest, "X-Checksum-Sha256 is required: the hex sha256 of the part")
	}
	state := s.sessions.state(uploadID)
	if err := state.beginPart(number); err != nil {
		return nil, err
	}
	defer state.endPart(number)
	extendDeadlines(w)
	if err := regfs.CheckFreeSpace(s.cfg.MinFreeSpace, s.reg.Layout.UploadSessionsDir(), partSize); err != nil {
		return nil, err
	}

	dir := s.sessionDir(uploadID)
	touchSession(dir)
	if err := os.Remove(partMarker(dir, number)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	data, err := os.OpenFile(filepath.Join(dir, sessionDataName), os.O_WRONLY, 0)
	if err != nil {
		return nil, err
	}
	defer data.Close()
	hash := sha256.New()
	transfer := progress.Start(ctx, "upload part", "client", "disk",
		fmt.Sprintf("%s part %d/%d", path.Join(product, version, session.FileName), number, session.PartsCount), partSize)
	written, err := io.Copy(io.MultiWriter(io.NewOffsetWriter(data, offset), hash, transfer), http.MaxBytesReader(w, r.Body, partSize))
	transfer.Done(err)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return nil, core.Errorf(http.StatusBadRequest, "part %d must be %d bytes", number, partSize)
		}
		return nil, fmt.Errorf("reading part %d: %w", number, err)
	}
	if written != partSize {
		return nil, core.Errorf(http.StatusBadRequest, "part %d is %d bytes, not %d", number, written, partSize)
	}
	if err := data.Close(); err != nil {
		return nil, err
	}
	sum := hex.EncodeToString(hash.Sum(nil))
	if sum != expectedSha256 {
		return nil, core.Errorf(http.StatusUnprocessableEntity, "sha256 mismatch for part %d: got %s, X-Checksum-Sha256 says %s", number, sum, expectedSha256)
	}
	if err := writeFileAtomic(partMarker(dir, number), fmt.Appendf(nil, "%s %d\n", sum, partSize)); err != nil {
		return nil, err
	}
	touchSession(dir)
	slog.DebugContext(ctx, "upload part received", "upload_id", uploadID, "part", number, "size", partSize)
	return &uploadedPart{Number: number, Size: partSize, Sha256: sum}, nil
}

// sessionStatus answers GET /{product}/artifacts/{version}/uploads/{id}: the session and the
// parts received so far. Parts being received are not listed.
func (s *uploader) sessionStatus(r *http.Request) (*sessionResponse, error) {
	product, version, _, _, err := s.target(r)
	if err != nil {
		return nil, err
	}
	session, err := s.loadSession(r.PathValue("id"), product, version)
	if err != nil {
		return nil, err
	}
	parts, err := uploadedParts(s.sessionDir(session.UploadID))
	if err != nil {
		return nil, err
	}
	if parts == nil {
		parts = []uploadedPart{}
	}
	return s.sessionResponse(session, parts), nil
}

// missingParts lists the parts of session without a marker among parts.
func missingParts(session *uploadSession, parts []uploadedPart) []int {
	received := make(map[int]bool, len(parts))
	for _, part := range parts {
		received[part.Number] = true
	}
	var missing []int
	for number := 1; number <= session.PartsCount; number++ {
		if !received[number] {
			missing = append(missing, number)
		}
	}
	return missing
}

// formatPartNumbers writes numbers as "3, 7, 12", the first 50 then how many more.
func formatPartNumbers(numbers []int) string {
	const shown = 50
	var b strings.Builder
	for i, n := range numbers[:min(len(numbers), shown)] {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strconv.Itoa(n))
	}
	if len(numbers) > shown {
		fmt.Fprintf(&b, " and %d more", len(numbers)-shown)
	}
	return b.String()
}

// completeSession answers POST /{product}/artifacts/{version}/uploads/{id}/complete. While it
// runs, new parts and a second completion answer 409. It checks that every part arrived, then
// the sha256 of the whole file against the one of the client, then stages the file with
// stageFile, as PUT does. On a failure the session is kept: the client may send parts again,
// complete again, or abandon it.
func (s *uploader) completeSession(w http.ResponseWriter, r *http.Request) (*putResult, *uploadSession, error) {
	ctx := r.Context()
	product, version, finalKey, stagingKey, err := s.target(r)
	if err != nil {
		return nil, nil, err
	}
	uploadID := r.PathValue("id")
	session, err := s.loadSession(uploadID, product, version)
	if err != nil {
		return nil, nil, err
	}
	var request struct {
		Sha256 string `json:"sha256"`
	}
	if err := decodeSessionRequest(w, r, &request); err != nil {
		return nil, session, err
	}
	expectedSha256 := strings.ToLower(request.Sha256)
	if !validSha256(expectedSha256) {
		return nil, session, core.Errorf(http.StatusBadRequest, "sha256 is required: the hex sha256 of the whole file")
	}
	state := s.sessions.state(uploadID)
	if err := state.beginCompletion(); err != nil {
		return nil, session, err
	}
	completed := false
	defer func() {
		if !completed {
			state.endCompletion()
		}
	}()

	dir := s.sessionDir(uploadID)
	touchSession(dir)
	parts, err := uploadedParts(dir)
	if err != nil {
		return nil, session, err
	}
	if missing := missingParts(session, parts); len(missing) > 0 {
		return nil, session, core.Errorf(http.StatusUnprocessableEntity, "missing parts: %s", formatPartNumbers(missing))
	}
	extendDeadlines(w)
	dataPath := filepath.Join(dir, sessionDataName)
	sum, err := syncAndHash(r, dataPath, path.Join(product, version, session.FileName), session.FileSize)
	if err != nil {
		return nil, session, err
	}
	if sum != expectedSha256 {
		return nil, session, core.Errorf(http.StatusUnprocessableEntity, "sha256 mismatch: got %s, the client says %s", sum, expectedSha256)
	}
	result, err := s.stageFile(ctx, product, version, finalKey, stagingKey, session.FileName, dataPath, session.FileSize, sum, s.cfg.MaxChunkedFileSize)
	if err != nil {
		return nil, session, err
	}
	completed = true
	if err := os.RemoveAll(dir); err != nil {
		slog.Warn("upload session staged but not removed: the purge will remove it", "upload_id", uploadID, "error", err)
	}
	s.sessions.forget(uploadID)
	return result, session, nil
}

// syncAndHash flushes the file at dataPath to the disk, then reads it whole to hash it, with
// its progress at the debug level.
func syncAndHash(r *http.Request, dataPath, file string, size int64) (string, error) {
	data, err := os.OpenFile(dataPath, os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	defer data.Close()
	if err := data.Sync(); err != nil {
		return "", err
	}
	hash := sha256.New()
	transfer := progress.Start(r.Context(), "sha256", "disk", "server", file, size)
	_, err = io.Copy(hash, progress.Reader(transfer, data))
	transfer.Done(err)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// abortSession answers DELETE /{product}/artifacts/{version}/uploads/{id}: the session and
// its parts are removed. 409 while it is being completed.
func (s *uploader) abortSession(r *http.Request) (*uploadSession, error) {
	product, version, _, _, err := s.target(r)
	if err != nil {
		return nil, err
	}
	uploadID := r.PathValue("id")
	session, err := s.loadSession(uploadID, product, version)
	if err != nil {
		return nil, err
	}
	if s.sessions.state(uploadID).isCompleting() {
		return session, core.Errorf(http.StatusConflict, "the upload session is being completed")
	}
	if err := os.RemoveAll(s.sessionDir(uploadID)); err != nil {
		return session, err
	}
	s.sessions.forget(uploadID)
	return session, nil
}

// capabilities is GET /capabilities: how a client may upload and download. It needs no token;
// an older server answers 404, and the client falls back to PUT.
func (s *uploader) capabilities() map[string]any {
	downloadMode := "proxy"
	if s.reg.Layout.SignedDownloadTTL() > 0 {
		downloadMode = "redirect"
	}
	authBlock := map[string]any{"schemes": s.loginSchemes(), "session": s.loginSessions != nil}
	if s.oidc != nil {
		authBlock["oidc"] = s.oidcLogins()
	}
	return map[string]any{
		"uploads": map[string]any{
			"sessions":             s.authChain.Enabled(),
			"part_size":            s.cfg.PartSize,
			"max_parts":            maxPartsPerSession,
			"max_file_size":        s.cfg.MaxChunkedFileSize,
			"max_simple_file_size": s.cfg.MaxFileSize,
		},
		"downloads": map[string]any{"ranges": true, "mode": downloadMode},
		"auth":      authBlock,
	}
}

// oidcLogin is one OIDC login in GET /capabilities: what the web interface needs to show its
// button or its form. Never a client id, a secret or an address of the issuer.
type oidcLogin struct {
	oidc.Provider
	// Login is the path of the login route of the issuer: GET it to log in by redirect (with
	// ?return_to=/path), POST it a user name and a password to self-login.
	Login string `json:"login"`
	// Logout is the path of the logout at the issuer (a form: csrf_token, return_to), only when
	// the issuer offers it (end_session_endpoint) and the server knows where it comes back.
	Logout string `json:"logout,omitempty"`
}

// oidcLogins lists the OIDC logins, in the order of the configuration.
func (s *uploader) oidcLogins() []oidcLogin {
	providers := s.oidc.Providers()
	logins := make([]oidcLogin, 0, len(providers))
	for _, provider := range providers {
		login := oidcLogin{Provider: provider, Login: OIDCPathPrefix + url.PathEscape(provider.Name) + "/login"}
		if s.oidc.LogoutOffered(provider.Name) {
			login.Logout = OIDCPathPrefix + url.PathEscape(provider.Name) + "/logout"
		}
		logins = append(logins, login)
	}
	return logins
}

// loginSchemes are the accepted Authorization schemes in lower case, such as basic and bearer;
// empty without authentication. The web interface builds its login form from them.
func (s *uploader) loginSchemes() []string {
	var schemes []string
	for _, scheme := range s.schemes() {
		schemes = append(schemes, strings.ToLower(scheme))
	}
	return schemes
}

// addSessionRoutes registers GET /capabilities and the routes of the upload sessions. refused
// audits and answers a request that failed after authentication.
func (s *uploader) addSessionRoutes(refused func(w http.ResponseWriter, r *http.Request, event string, err error, extra map[string]any)) {
	mux := s.reg.Mux
	sessionFields := func(r *http.Request, session *uploadSession) map[string]any {
		fields := map[string]any{"upload_id": r.PathValue("id")}
		if session != nil {
			fields["name"] = session.FileName
		}
		return fields
	}

	mux.HandleFunc("GET /capabilities", func(w http.ResponseWriter, r *http.Request) {
		core.WriteJSON(w, http.StatusOK, s.capabilities())
	})
	s.handle("POST /{product}/artifacts/{version}/uploads", auth.PermissionPublish, func(w http.ResponseWriter, r *http.Request) {
		response, session, err := s.openSession(w, r)
		if err != nil {
			refused(w, r, "upload_session_refused", err, nil)
			return
		}
		s.record(r, "upload_session_created", map[string]any{
			"product": session.Product, "version": session.Version, "name": session.FileName, "size": session.FileSize,
			"parts_count": session.PartsCount, "upload_id": session.UploadID,
		})
		core.WriteJSON(w, http.StatusCreated, response)
	})
	s.handle("PUT /{product}/artifacts/{version}/uploads/{id}/parts/{number}", auth.PermissionPublish, func(w http.ResponseWriter, r *http.Request) {
		part, err := s.putPart(w, r)
		if err != nil {
			core.WriteError(w, r, err) // no audit per part: there may be thousands
			return
		}
		core.WriteJSON(w, http.StatusOK, part)
	})
	s.handle("GET /{product}/artifacts/{version}/uploads/{id}", auth.PermissionPublish, func(w http.ResponseWriter, r *http.Request) {
		response, err := s.sessionStatus(r)
		if err != nil {
			core.WriteError(w, r, err)
			return
		}
		core.WriteJSON(w, http.StatusOK, response)
	})
	s.handle("POST /{product}/artifacts/{version}/uploads/{id}/complete", auth.PermissionPublish, func(w http.ResponseWriter, r *http.Request) {
		result, session, err := s.completeSession(w, r)
		if err != nil {
			refused(w, r, "upload_refused", err, sessionFields(r, session))
			return
		}
		s.record(r, "upload", map[string]any{
			"product": session.Product, "version": session.Version, "name": result.Name, "size": result.Size,
			"sha256": result.Sha256, "replaced": result.replaced,
			"chunked": true, "parts_count": session.PartsCount, "upload_id": session.UploadID,
		})
		core.WriteJSON(w, http.StatusCreated, result)
	})
	s.handle("DELETE /{product}/artifacts/{version}/uploads/{id}", auth.PermissionPublish, func(w http.ResponseWriter, r *http.Request) {
		session, err := s.abortSession(r)
		if err != nil {
			refused(w, r, "upload_session_refused", err, sessionFields(r, session))
			return
		}
		s.record(r, "upload_session_aborted", map[string]any{
			"product": session.Product, "version": session.Version, "name": session.FileName,
			"upload_id": session.UploadID,
		})
		w.WriteHeader(http.StatusNoContent)
	})
}
