// Package webapp serves the web interface (localreui) on its own port, next to the API.
//
// The interface is optional. Its files are embedded only in a binary built with the tag
// "webapp", after the CI extracted them into build/; Bundled tells whether this binary holds
// them. The package knows nothing of the registry: the server only receives an http.Handler.
package webapp

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

// HealthPath is the liveness probe of the interface server; it never reaches the application.
const HealthPath = "/healthz"

// ConfigPath gives the application the address of the API, read at runtime: the same build
// runs against any API.
const ConfigPath = "/config.json"

// assetsDir holds the files whose names carry a hash of their content: they never change.
const assetsDir = "assets"

// Bundled returns the interface embedded in this binary, and whether there is one: a build
// without the "webapp" tag, or whose build/ lacks index.html or assets/, has none.
func Bundled() (fs.FS, bool) {
	files := embedded()
	if files == nil || !Complete(files) {
		return nil, false
	}
	return files, true
}

// Complete reports whether files holds an interface: index.html and the assets/ directory.
func Complete(files fs.FS) bool {
	index, err := fs.Stat(files, "index.html")
	if err != nil || !index.Mode().IsRegular() {
		return false
	}
	assets, err := fs.Stat(files, assetsDir)
	return err == nil && assets.IsDir()
}

// Config is what the interface server tells the application and the browser.
type Config struct {
	// APIURL is the address the browser reaches the API at, such as https://registry.corp.example.
	APIURL string
	// BasePath is the path the interface is served under, such as /registry: the base it was
	// built with (VITE_BASE_PATH). Empty: the root.
	BasePath string
}

// file is one file of the interface, read once at startup.
type file struct {
	content []byte
	etag    string
}

type handler struct {
	files  map[string]file // by slash-separated path, without leading slash
	config []byte          // body of ConfigPath
	csp    string
	base   string // Config.BasePath, such as /registry; "" for the root
}

// Handler serves files as a single-page application, under cfg.BasePath (written <base>):
//
//	/healthz, <base>/healthz           liveness probe
//	/config.json, <base>/config.json   {"apiUrl": ...}
//	<base>/assets/<file>               cached for a year; a missing asset answers 404, never index.html
//	<base>/<file>                      an existing file, revalidated at each use
//	<base>, /                          with a base path: 301 to <base>/
//	anything else under <base>/        index.html, so that the application routes the path itself
//	anything else                      404
//
// Files are read and hashed (ETag) once, here: embedded files have no modification time.
// Hidden files (.gitkeep) are never served. Only GET and HEAD are allowed.
func Handler(files fs.FS, cfg Config) (http.Handler, error) {
	if !Complete(files) {
		return nil, fmt.Errorf("web interface: index.html or %s/ is missing", assetsDir)
	}
	h := &handler{files: map[string]file{}, base: strings.TrimSuffix(cfg.BasePath, "/")}
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name != "." && hidden(name) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		content, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(content)
		h.files[name] = file{content: content, etag: `"` + hex.EncodeToString(sum[:16]) + `"`}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("web interface: %w", err)
	}
	h.config, err = json.Marshal(map[string]string{"apiUrl": cfg.APIURL})
	if err != nil {
		return nil, err
	}
	h.csp = contentSecurityPolicy(cfg.APIURL)
	return h, nil
}

// contentSecurityPolicy allows the page's own files, and requests and forms to the API only.
// Forms go to the API for the logout at an OIDC provider (POST /auth/oidc/{name}/logout); the
// API answers with its own page, or a redirect back to the interface ('self').
func contentSecurityPolicy(apiURL string) string {
	apiOrigins := "'self'"
	if u, err := url.Parse(apiURL); err == nil && u.Scheme != "" && u.Host != "" {
		apiOrigins += " " + u.Scheme + "://" + u.Host
	}
	return "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
		"font-src 'self'; connect-src " + apiOrigins + "; object-src 'none'; base-uri 'self'; " +
		"frame-ancestors 'none'; form-action " + apiOrigins
}

// hidden reports a path with a segment starting with a dot.
func hidden(name string) bool {
	for segment := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(segment, ".") {
			return true
		}
	}
	return false
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Content-Security-Policy", h.csp)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	header.Set("X-Frame-Options", "DENY")

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		header.Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	clean := path.Clean("/" + r.URL.Path)
	switch clean {
	case HealthPath, h.base + HealthPath:
		header.Set("Cache-Control", "no-store")
		header.Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
		return
	case ConfigPath, h.base + ConfigPath:
		header.Set("Cache-Control", "no-cache")
		header.Set("Content-Type", "application/json")
		_, _ = w.Write(h.config)
		return
	}
	if h.base != "" {
		if clean == "/" || r.URL.Path == h.base {
			// The application only works under its base: /registry/ is its home page.
			http.Redirect(w, r, h.base+"/", http.StatusMovedPermanently)
			return
		}
		if clean != h.base && !strings.HasPrefix(clean, h.base+"/") {
			http.NotFound(w, r)
			return
		}
		clean = strings.TrimPrefix(clean, h.base)
	}
	name := strings.TrimPrefix(clean, "/")

	if f, ok := h.files[name]; ok {
		if strings.HasPrefix(name, assetsDir+"/") {
			header.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			header.Set("Cache-Control", "no-cache")
		}
		h.serve(w, r, name, f)
		return
	}
	if strings.HasPrefix(name, assetsDir+"/") || hidden(name) {
		// HTML in place of a script or a style would only hide the error.
		http.NotFound(w, r)
		return
	}
	header.Set("Cache-Control", "no-cache")
	h.serve(w, r, "index.html", h.files["index.html"])
}

// serve writes f with its ETag; http.ServeContent answers HEAD, Range and If-None-Match (304).
func (h *handler) serve(w http.ResponseWriter, r *http.Request, name string, f file) {
	w.Header().Set("ETag", f.etag)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(f.content))
}

// localRef matches the local src and href of index.html: a path from the root, not //host.
var localRef = regexp.MustCompile(`(?i)\b(?:src|href)\s*=\s*["']?(/[^/"'\s>][^"'\s>]*)`)

// MisplacedFiles returns the files index.html loads that are not under basePath, or that
// files does not hold there: the interface was built for another base path (VITE_BASE_PATH)
// than the one it is served under, and the browser would get index.html in their place.
func MisplacedFiles(files fs.FS, basePath string) []string {
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		return nil
	}
	base := strings.TrimSuffix(basePath, "/")
	var misplaced []string
	for _, m := range localRef.FindAllSubmatch(index, -1) {
		ref := string(m[1])
		if i := strings.IndexAny(ref, "?#"); i >= 0 {
			ref = ref[:i]
		}
		name, under := strings.CutPrefix(ref, base+"/")
		if !under {
			misplaced = append(misplaced, ref)
			continue
		}
		if info, err := fs.Stat(files, name); err != nil || !info.Mode().IsRegular() {
			misplaced = append(misplaced, ref)
		}
	}
	return misplaced
}
