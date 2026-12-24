package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nivekalara237/local-registry/internal/audit"
	"github.com/nivekalara237/local-registry/internal/progress"
	"github.com/nivekalara237/local-registry/internal/storage"
)

// ErrNotFound makes an AddRouteE handler answer 404. Errors wrapping
// fs.ErrNotExist do the same; an *HTTPError answers its own status; any other error answers 500.
var ErrNotFound = errors.New("not found")

// Registry is what every route shares: the router, the asset tree and the audit log.
type Registry struct {
	Mux    *http.ServeMux
	Layout Layout
	// Audit receives the upload routes' audit events; nil sends them to slog (see audit.AuditLog.Record).
	// It is read at each event, so it may be set after the routes are registered.
	Audit *audit.AuditLog
	// UploadMu serialises the moves into staging, the publish step and the staging purge,
	// so a file can never land in a version while (or after) it is published or purged.
	UploadMu sync.Mutex
	// Guard, when set, wraps every route: it protects the reads (see endpoints.UploadConfig.ProtectReads).
	Guard func(http.Handler) http.Handler
	// Background are the tasks to run while the server serves, such as the purge of the login
	// sessions; each returns when its context is done.
	Background []func(ctx context.Context)
}

// Handler returns the routes, behind Guard when one is set.
func (reg *Registry) Handler() http.Handler {
	if reg.Guard == nil {
		return reg.Mux
	}
	return reg.Guard(reg.Mux)
}

// NewRegistry returns a Registry with no route, serving the asset tree under assetPath.
func NewRegistry(assetPath string) *Registry {
	return &Registry{Mux: http.NewServeMux(), Layout: NewLayout(assetPath)}
}

// HTTPError is an error whose status and message are sent to the client as is.
type HTTPError struct {
	Status int
	Msg    string
}

func (e *HTTPError) Error() string { return e.Msg }

// Errorf returns an *HTTPError: its status and message are sent to the client as is.
func Errorf(status int, format string, a ...any) error {
	return &HTTPError{Status: status, Msg: fmt.Sprintf(format, a...)}
}

// WriteJSON answers v as JSON with status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ErrorStatus is the status and client-safe message for err.
func ErrorStatus(err error) (int, string) {
	var he *HTTPError
	switch {
	case errors.As(err, &he):
		return he.Status, he.Msg
	case errors.Is(err, ErrNotFound), errors.Is(err, fs.ErrNotExist):
		return http.StatusNotFound, "not found"
	}
	return http.StatusInternalServerError, "internal error"
}

// WriteError answers err as {"error": "..."}. Only HTTPError messages reach the client;
// other errors may hold paths and are only logged.
func WriteError(w http.ResponseWriter, req *http.Request, err error) {
	status, msg := ErrorStatus(err)
	level := slog.LevelWarn
	if status >= 500 {
		level = slog.LevelError
	}
	slog.Log(req.Context(), level, "request failed", "method", req.Method, "path", req.URL.Path, "status", status, "error", err)
	WriteJSON(w, status, map[string]string{"error": msg})
}

var pathVarRe = regexp.MustCompile(`\{([^}]+)\}`)

func pattern(uri, method string) string {
	return fmt.Sprintf("%s /%s", strings.ToUpper(method), strings.TrimLeft(uri, "/"))
}

// AddRoute registers a JSON route; f receives the path values in the order they appear in uri.
func (s *Registry) AddRoute(uri, method string, f func(ctx context.Context, s ...string) any) {
	s.AddRouteE(uri, method, func(ctx context.Context, pvs ...string) (any, error) {
		return f(ctx, pvs...), nil
	})
}

// AddRouteE is AddRoute for handlers that can fail: the error becomes a JSON
// {"error": "..."} body: 404 for ErrNotFound and fs.ErrNotExist, an *HTTPError's own status, else 500.
func (s *Registry) AddRouteE(uri, method string, f func(ctx context.Context, s ...string) (any, error)) {
	var varNames []string
	for _, match := range pathVarRe.FindAllStringSubmatch(uri, -1) {
		varNames = append(varNames, match[1])
	}

	s.Mux.HandleFunc(pattern(uri, method), func(w http.ResponseWriter, req *http.Request) {
		values := make([]string, len(varNames))
		for i, name := range varNames {
			values[i] = req.PathValue(name)
		}

		res, err := f(req.Context(), values...)
		if err != nil {
			WriteError(w, req, err)
			return
		}
		WriteJSON(w, http.StatusOK, res)
	})
}

// AddFileRoute serves the file named by the path value filename, relative to the asset path.
// Only public files are served (see IsPublicFile); anything else, directories included, answers 404.
// The file is opened through an os.Root, so a symbolic link cannot lead outside the asset path.
func (s *Registry) AddFileRoute(uri, method, filename string) {
	s.Mux.HandleFunc(pattern(uri, method), func(writer http.ResponseWriter, req *http.Request) {
		bcknd, signTTL := s.Layout.Store(), s.Layout.SignedDownloadTTL()
		if uri == "" {
			pwd, err := os.Getwd()
			if err != nil {
				http.Error(writer, "internal error", http.StatusInternalServerError)
				return
			}
			bcknd, signTTL = storage.NewDisk(pwd), 0
		}

		// PathValue has already decoded the name once (%2F → /); it is not decoded again,
		// so "+" and "%" in a name mean themselves and a double-encoded path stays inert.
		name := strings.TrimLeft(req.PathValue(filename), "/")
		if !IsPublicFile(name) {
			http.NotFound(writer, req)
			return
		}
		ServeFile(writer, req, bcknd, name, signTTL)
	})
}

// ServeFile sends key of backend as an attachment. A missing key, a directory or any other
// non-regular file answers 404. Range and conditional requests (If-Modified-Since,
// If-None-Match, If-Range) are handled by http.ServeContent, with the ETag of the object, or
// one made of its size and modification time: a published file never changes.
// With signTTL > 0 and a backend that signs URLs, the file is not streamed: see redirectFile.
func ServeFile(w http.ResponseWriter, req *http.Request, backend storage.AbstractBackend, key string, signTTL time.Duration) {
	if signer, ok := backend.(storage.Signer); ok && signTTL > 0 && backend.Caps().SignedURL {
		redirectFile(w, req, backend, signer, key, signTTL)
		return
	}
	ctx := req.Context()
	object, err := backend.Open(ctx, key)
	if err != nil {
		http.NotFound(w, req)
		return
	}
	defer object.Close()

	var info storage.Info
	if d, ok := object.(storage.Described); ok {
		info = d.Info()
	} else if info, err = backend.Stat(ctx, key); err != nil {
		http.NotFound(w, req)
		return
	}
	setFileHeaders(w, key, info)
	tr := progress.Start(ctx, "download", storage.Name(backend), "client",
		strings.TrimPrefix(key, "bin.local/assets/binaries/"), info.Size)
	content := &deadlineReader{ReadSeeker: progress.Reader(tr, object).(io.ReadSeeker), rc: http.NewResponseController(w)}
	http.ServeContent(w, req, path.Base(key), info.ModTime, content)
	tr.Done(ctx.Err())
}

// setFileHeaders sets the headers of key, described by info, served as an attachment.
func setFileHeaders(w http.ResponseWriter, key string, info storage.Info) {
	etag := info.ETag
	if etag == "" {
		etag = fmt.Sprintf(`"%x-%x"`, info.Size, info.ModTime.UnixNano())
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition",
		mime.FormatMediaType("attachment",
			map[string]string{"filename": path.Base(key)}))
	w.Header().Set("ETag", etag)
}

// redirectFile answers a download of key without streaming it. The key is checked first (a
// missing one answers 404 here, not an error page of the store). A HEAD is answered here: a URL
// signed for GET does not take a HEAD. A conditional GET the file matches answers 304 here.
// Any other GET answers 302 to a URL signed for signTTL; Range follows the redirect to the
// store. The signed URL grants access to the file: it is never logged.
func redirectFile(w http.ResponseWriter, req *http.Request, backend storage.AbstractBackend, signer storage.Signer, key string, signTTL time.Duration) {
	ctx := req.Context()
	info, err := backend.Stat(ctx, key)
	if errors.Is(err, fs.ErrNotExist) {
		http.NotFound(w, req)
		return
	}
	if err != nil {
		WriteError(w, req, err)
		return
	}
	setFileHeaders(w, key, info)
	if !info.ModTime.IsZero() {
		w.Header().Set("Last-Modified", info.ModTime.UTC().Format(http.TimeFormat))
	}
	if notModified(req, w.Header().Get("ETag"), info.ModTime) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if req.Method == http.MethodHead {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
		w.WriteHeader(http.StatusOK)
		return
	}
	u, err := signer.SignedURL(ctx, key, path.Base(key), signTTL)
	if err != nil {
		WriteError(w, req, err)
		return
	}
	for _, h := range []string{"Content-Type", "Content-Disposition", "ETag", "Last-Modified"} {
		w.Header().Del(h) // headers of the file, sent by the store
	}
	w.Header().Set("Location", u)
	w.Header().Set("Cache-Control", "no-store") // the URL expires
	w.WriteHeader(http.StatusFound)
	slog.DebugContext(ctx, "download redirected", "key", key, "size", info.Size, "ttl", signTTL)
}

// notModified reports whether the conditional headers of req match the file of etag and
// modTime, as http.ServeContent decides: If-None-Match first, else If-Modified-Since.
func notModified(req *http.Request, etag string, modTime time.Time) bool {
	if inm := req.Header.Get("If-None-Match"); inm != "" {
		for t := range strings.SplitSeq(inm, ",") {
			t = strings.TrimSpace(t)
			if t == "*" || strings.TrimPrefix(t, "W/") == strings.TrimPrefix(etag, "W/") {
				return true
			}
		}
		return false
	}
	ims, err := http.ParseTime(req.Header.Get("If-Modified-Since"))
	return err == nil && !modTime.IsZero() && !modTime.Truncate(time.Second).After(ims)
}

// downloadIdleTimeout replaces, while a file is sent, the fixed write deadline of the server:
// a download may last as long as it needs, as long as it never stalls longer than this.
var downloadIdleTimeout = 20 * time.Second

// deadlineReader pushes the write deadline of the response further at each read, so the
// deadline bounds the time between two chunks instead of the whole download.
type deadlineReader struct {
	io.ReadSeeker
	rc       *http.ResponseController
	extended time.Time
}

// Read extends the write deadline, at most 20 times per downloadIdleTimeout, then reads the next chunk.
func (p *deadlineReader) Read(b []byte) (int, error) {
	if now := time.Now(); now.Sub(p.extended) >= downloadIdleTimeout/20 {
		_ = p.rc.SetWriteDeadline(now.Add(downloadIdleTimeout))
		p.extended = now
	}
	return p.ReadSeeker.Read(b)
}
