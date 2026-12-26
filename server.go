package local_registry

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nivekalara237/local-registry/internal/audit"
	"github.com/nivekalara237/local-registry/internal/core"
	"github.com/nivekalara237/local-registry/internal/endpoints"
	regfs "github.com/nivekalara237/local-registry/internal/fs"
)

const (
	// defaultWriteTimeout bounds each response; a route that needs longer (upload)
	// moves its own deadlines with http.ResponseController.
	defaultWriteTimeout = 20 * time.Second
	shutdownTimeout     = 10 * time.Second
	// maxHeaderBytes bounds the request headers on both servers; real clients send a few KiB.
	maxHeaderBytes = 64 << 10
)

type LocalRegistryServer struct {
	port    int
	address string
	// reg holds the routes, the asset tree and the audit log every route shares.
	reg *core.Registry

	// tlsConfig, when set by SetTLS, makes the server speak HTTPS only.
	tlsConfig *tls.Config
	// uploadCfg is set by AddUploadRoutes; ServeContext purges stale uploads with it.
	uploadCfg *UploadConfig

	// corsOrigins are the browser origins allowed to read the API (SetCORS); none: no CORS.
	corsOrigins []string
	// webapp, set by SetWebApp, is served on its own port next to the API; nil: API only.
	webapp     http.Handler
	webappAddr string // host:port of the web interface
}

// SetCORS lets web pages of these origins, such as https://ui.corp.example, read the API
// from a browser: GET and HEAD only, without credentials. Upload routes stay out of reach.
func (s *LocalRegistryServer) SetCORS(origins []string) {
	s.corsOrigins = origins
}

// SetWebApp serves h, the web interface, on address:port next to the API. Both servers
// start and stop together: if one fails, the other is shut down.
func (s *LocalRegistryServer) SetWebApp(h http.Handler, address string, port int) {
	s.webapp = h
	s.webappAddr = net.JoinHostPort(address, strconv.Itoa(port))
}

// SetTLS makes the server speak HTTPS only, with the PEM certificate (chain) and key in the
// two files. The pair is loaded now, so a bad file fails here rather than at the first client.
func (s *LocalRegistryServer) SetTLS(certFile, keyFile string) error {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return fmt.Errorf("loading TLS certificate: %w", err)
	}
	s.tlsConfig = &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}
	return nil
}

// TLSEnabled reports whether SetTLS succeeded.
func (s *LocalRegistryServer) TLSEnabled() bool {
	return s.tlsConfig != nil
}

func NewLocalRegistryServer(port int, addr, absoluteAssetPath string) *LocalRegistryServer {
	return &LocalRegistryServer{
		port:    port,
		address: addr,
		reg:     core.NewRegistry(absoluteAssetPath),
	}
}

// NewLocalRegistryServerWith is NewLocalRegistryServer on the layout l, whose backends may be
// other than the disk (see NewLayoutWith).
func NewLocalRegistryServerWith(port int, addr string, l Layout) *LocalRegistryServer {
	reg := core.NewRegistry(l.Root())
	reg.Layout = l
	return &LocalRegistryServer{port: port, address: addr, reg: reg}
}

// Layout returns the asset tree the routes read and write.
func (s *LocalRegistryServer) Layout() Layout {
	return s.reg.Layout
}

// Handler returns the routes registered so far, without logging or listening.
func (s *LocalRegistryServer) Handler() http.Handler {
	return s.reg.Handler()
}

// SetAuditLog sends audit events to a. Without one, they go to the standard log (slog) only.
func (s *LocalRegistryServer) SetAuditLog(a *AuditLog) {
	s.reg.Audit = a
}

// AddRoute registers a JSON route; f receives the path values in the order they appear in uri.
func (s *LocalRegistryServer) AddRoute(uri, method string, f func(ctx context.Context, s ...string) any) {
	s.reg.AddRoute(uri, method, f)
}

// AddRouteE is AddRoute for handlers that can fail: the error becomes a JSON
// {"error": "..."} body: 404 for ErrNotFound and fs.ErrNotExist, an *HTTPError's own status, else 500.
func (s *LocalRegistryServer) AddRouteE(uri, method string, f func(ctx context.Context, s ...string) (any, error)) {
	s.reg.AddRouteE(uri, method, f)
}

// AddFileRoute serves the file named by the path value filename, relative to the asset path.
// Only public files are served (see IsPublicFile); anything else, directories included, answers 404.
// The file is opened through an os.Root, so a symbolic link cannot lead outside the asset path.
func (s *LocalRegistryServer) AddFileRoute(uri, method, filename string) {
	s.reg.AddFileRoute(uri, method, filename)
}

// AddUploadRoutes registers the two-step upload of a release, and the download of its files:
//
//	PUT  /{product}/artifacts/{version}/files/{name}   stream one file into staging
//	POST /{product}/artifacts/{version}/publish        check the staged files and publish them at once
//	GET  /{product}/artifacts/{version}/files/{name}   download a file of a published version
//
// artifacts.json must be uploaded last: it is refused while a file it lists is missing.
// Publishing rewrites it so that each "path" is the file's GET URL, and keeps the uploaded
// one as artifacts.goreleaser.json.
// A published version is immutable: PUT and POST answer 409 once it exists.
// Every accepted or refused request is recorded in the audit log (see SetAuditLog).
func (s *LocalRegistryServer) AddUploadRoutes(cfg UploadConfig) {
	cfg = endpoints.AddUploadRoutes(s.reg, cfg)
	s.uploadCfg = &cfg
}

// AddReleaseRoutes registers the read-only release routes:
//
//	POST /releases/{product}/{version}            files of a version, with their download URL
//	POST /releases/{version}                  deprecated: the same for product "gitlab"
//	GET  /artifacts/metadatas/{product}?version=  metadata.json of a version (default: latest)
//
// publicURL, when set, makes the download URLs absolute (see UploadConfig.PublicURL).
func (s *LocalRegistryServer) AddReleaseRoutes(publicURL string) {
	endpoints.AddReleaseRoutes(s.reg, publicURL)
}

// AddProductRoutes registers the read-only routes of the local-registry/v1 standard:
//
//	GET /products                        every product, with its latest version
//	GET /{product}/index                 index of a product and its versions
//	GET /{product}/releases/{version}    release.json of a version ("latest" allowed)
func (s *LocalRegistryServer) AddProductRoutes() {
	endpoints.AddProductRoutes(s.reg)
}

func (s *LocalRegistryServer) AddProductSchema() {
	endpoints.AddProductSchemaRoutes(s.reg)
}

// statusRecorder captures the status and size of a response for the request log.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController reach the underlying connection.
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// healthPath is the liveness probe: orchestrators call it every few seconds. livePath is the
// same probe under the Kubernetes name.
const (
	healthPath = "/healthz"
	livePath   = "/livez"
)

// logMiddleware logs every request at the info level, except a successful liveness probe,
// logged at the debug level only: a probe every second would flood the logs.
func logMiddleware(next http.Handler) http.Handler {
	return logRequests("api", next, quietHealthProbe)
}

// quietHealthProbe reports a successful liveness probe.
func quietHealthProbe(r *http.Request, status int) bool {
	return (r.URL.Path == healthPath || r.URL.Path == livePath) && status < http.StatusBadRequest
}

// quietWebApp reports a request of the web interface that went well: a page loads a dozen
// files, and the liveness probe runs every few seconds. Both may sit under a base path.
func quietWebApp(r *http.Request, status int) bool {
	return status < http.StatusBadRequest &&
		(strings.HasSuffix(r.URL.Path, healthPath) || strings.Contains(r.URL.Path, "/assets/"))
}

// logRequests logs every request at the info level, or at the debug level when quiet says so.
func logRequests(where string, next http.Handler, quiet func(r *http.Request, status int) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		_ = http.NewResponseController(rec).SetWriteDeadline(start.Add(defaultWriteTimeout))

		next.ServeHTTP(rec, r)

		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		client := map[string]any{}
		audit.ClientFields(r, client)
		attrs := []any{
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"bytes", rec.bytes,
			"duration", time.Since(start),
			"remote", client["remote"],
			"where", where,
		}
		if fwd, ok := client["forwarded_for"]; ok {
			attrs = append(attrs, "forwarded_for", fwd)
		}

		level := slog.LevelInfo
		if quiet(r, rec.status) {
			level = slog.LevelDebug
		}
		slog.Log(r.Context(), level, "request", attrs...)
	})
}

// Serve listens until SIGINT or SIGTERM, then shuts down gracefully.
// It exits the process with status 1 if the address cannot be bound or the server fails.
func (s *LocalRegistryServer) Serve() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := s.ServeContext(ctx); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

// corsMiddleware lets the browsers of origins read the API. Only GET and HEAD get the CORS
// headers, and a preflight (OPTIONS) is answered here, before the routes, for them only:
// without login sessions, a page can never upload, even with a token. A page may send Authorization, to read a server
// with --anonymous-read=false or call /whoami, and read WWW-Authenticate on a 401. Requests
// from other origins pass unchanged.
//
// With loginSessions (auth.session.enable), the allowed origins may also send cookies
// (Access-Control-Allow-Credentials) and X-Requested-With, log in and out on
// endpoints.SessionPath, the self-login and logout routes of the OIDC issuers, read Retry-After, and
// write (POST, PUT, DELETE) with the session cookie and its anti-CSRF token
// (endpoints.CSRFHeader), never with Authorization. A login or logout from any other origin,
// and not from the server's own, is refused with 403 (login CSRF), as a write that sends the
// session cookie without Authorization. Without loginSessions, nothing changes.
func corsMiddleware(origins []string, loginSessions bool, next http.Handler) http.Handler {
	if len(origins) == 0 && !loginSessions {
		return next
	}
	allowed := make(map[string]bool, len(origins))
	for _, o := range origins {
		allowed[o] = true
	}
	allowHeaders, exposeHeaders := "Authorization, Range, If-None-Match, If-Modified-Since", "Link, Content-Range, Content-Length, Accept-Ranges, ETag, Last-Modified, WWW-Authenticate"
	if loginSessions {
		allowHeaders += ", " + endpoints.UIRequestHeader
		exposeHeaders += ", Retry-After"
	}
	// isSessionRoute reports whether a request of method to path logs in or out: the session
	// route, the self-login of an OIDC issuer, or the logout at an OIDC issuer.
	isSessionRoute := func(method, path string) bool {
		if !loginSessions {
			return false
		}
		return (path == endpoints.SessionPath && (method == http.MethodPost || method == http.MethodDelete)) ||
			((endpoints.IsOIDCLoginPath(path) || endpoints.IsOIDCLogoutPath(path)) && method == http.MethodPost)
	}
	// isCookieWrite reports whether a request of method writes, which a page of an allowed
	// origin may do with the session cookie.
	isCookieWrite := func(method string) bool {
		return loginSessions && (method == http.MethodPost || method == http.MethodPut || method == http.MethodDelete)
	}
	// sendsSessionCookie reports whether r would be authenticated by the session cookie.
	sendsSessionCookie := func(r *http.Request) bool {
		_, err := r.Cookie(endpoints.SessionCookieName)
		return err == nil && r.Header.Get("Authorization") == ""
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}
		foreign := !allowed[origin] && origin != ownOrigin(r)
		if isSessionRoute(r.Method, r.URL.Path) && foreign {
			core.WriteError(w, r, core.Errorf(http.StatusForbidden, "origin %s may not log in: add it to cors.allowed-origins", origin))
			return
		}
		if isCookieWrite(r.Method) && foreign && sendsSessionCookie(r) {
			core.WriteError(w, r, core.Errorf(http.StatusForbidden, "origin %s may not write with the session cookie: add it to cors.allowed-origins", origin))
			return
		}
		h := w.Header()
		h.Add("Vary", "Origin")
		if !allowed[origin] {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			h.Add("Vary", "Access-Control-Request-Method")
			h.Add("Vary", "Access-Control-Request-Headers")
			switch requested := r.Header.Get("Access-Control-Request-Method"); {
			case requested == http.MethodGet || requested == http.MethodHead:
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Access-Control-Allow-Methods", "GET, HEAD")
				h.Set("Access-Control-Allow-Headers", allowHeaders)
				h.Set("Access-Control-Max-Age", "600")
				if loginSessions {
					h.Set("Access-Control-Allow-Credentials", "true")
				}
			case isSessionRoute(requested, r.URL.Path):
				h.Set("Access-Control-Allow-Origin", origin)
				if endpoints.IsOIDCLoginPath(r.URL.Path) || endpoints.IsOIDCLogoutPath(r.URL.Path) {
					h.Set("Access-Control-Allow-Methods", "POST")
				} else {
					h.Set("Access-Control-Allow-Methods", "POST, DELETE")
				}
				// Content-Type: the self-login of an OIDC issuer sends JSON.
				h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, "+endpoints.UIRequestHeader)
				h.Set("Access-Control-Max-Age", "600")
				h.Set("Access-Control-Allow-Credentials", "true")
			case isCookieWrite(requested):
				// The session cookie and its anti-CSRF token only: no Authorization.
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Access-Control-Allow-Methods", "POST, PUT, DELETE")
				h.Set("Access-Control-Allow-Headers", "Content-Type, X-Checksum-Sha256, "+endpoints.CSRFHeader+", "+endpoints.UIRequestHeader)
				h.Set("Access-Control-Max-Age", "600")
				h.Set("Access-Control-Allow-Credentials", "true")
			}
			// Without Access-Control-Allow-Origin, the browser refuses the request.
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead || isSessionRoute(r.Method, r.URL.Path) || isCookieWrite(r.Method) {
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Expose-Headers", exposeHeaders)
			if loginSessions {
				h.Set("Access-Control-Allow-Credentials", "true")
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ownOrigin is the origin of the server as r reached it, such as http://localhost:8077: the
// web interface served by the API itself logs in from there.
func ownOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// endpoint is one HTTP server and the address it is bound to.
type endpoint struct {
	name   string // "api" or "webapp", in the logs and errors
	server *http.Server
	ln     net.Listener
}

// ServeContext binds every address first, so a busy port fails immediately and leaves no
// port open, then serves until ctx is done or a server fails, and drains in-flight requests
// of every server for up to 10 seconds.
func (s *LocalRegistryServer) ServeContext(ctx context.Context) error {
	apiLn, err := net.Listen("tcp", net.JoinHostPort(s.address, strconv.Itoa(s.port)))
	if err != nil {
		return err
	}
	servers := []endpoint{{
		name: "api",
		server: &http.Server{
			Handler:           logMiddleware(corsMiddleware(s.corsOrigins, s.uploadCfg != nil && s.uploadCfg.LoginSessionsEnabled(), s.reg.Handler())),
			ReadHeaderTimeout: 5 * time.Second,
			// No ReadTimeout nor WriteTimeout: logMiddleware sets a write deadline per request,
			// and the upload routes move both deadlines for their 30 min.
			IdleTimeout:    60 * time.Second,
			MaxHeaderBytes: maxHeaderBytes,
			TLSConfig:      s.tlsConfig,
		},
		ln: apiLn,
	}}
	if s.webapp != nil {
		webLn, err := net.Listen("tcp", s.webappAddr)
		if err != nil {
			_ = apiLn.Close()
			return fmt.Errorf("web interface: %w", err)
		}
		servers = append(servers, endpoint{
			name: "webapp",
			server: &http.Server{
				Handler:           logRequests("webapp", s.webapp, quietWebApp),
				ReadHeaderTimeout: 5 * time.Second,
				ReadTimeout:       10 * time.Second, // GET and HEAD only: no body to wait for
				WriteTimeout:      defaultWriteTimeout,
				IdleTimeout:       60 * time.Second,
				MaxHeaderBytes:    maxHeaderBytes,
				TLSConfig:         s.tlsConfig,
			},
			ln: webLn,
		})
	}
	scheme := "http"
	if s.tlsConfig != nil {
		scheme = "https"
	}

	fmt.Println("##################################################")
	fmt.Println("##          Local Registry Server               ##")
	fmt.Println("##################################################")
	fmt.Println("")
	fmt.Printf("Listen      : %s://%s\n", scheme, apiLn.Addr())
	if len(servers) > 1 {
		fmt.Printf("Web UI      : %s://%s\n", scheme, servers[1].ln.Addr())
	}
	fmt.Println("Start At    : " + time.Now().String())
	fmt.Println("Storage : " + strings.ToUpper(s.reg.Layout.Store().Name()))
	fmt.Println("Storage staging : " + strings.ToUpper(s.reg.Layout.Staging().Name()))
	fmt.Println("Assets Path : " + s.reg.Layout.Root())
	fmt.Println()

	if s.uploadCfg != nil && s.uploadCfg.StagingTTL > 0 {
		purgeCtx, stopPurge := context.WithCancel(ctx)
		defer stopPurge()
		go regfs.RunPurger(purgeCtx, s.reg, s.uploadCfg.StagingTTL, s.uploadCfg.SessionTTL)
	}
	if len(s.reg.Background) > 0 {
		backgroundCtx, stopBackground := context.WithCancel(ctx)
		defer stopBackground()
		for _, task := range s.reg.Background {
			go task(backgroundCtx)
		}
	}
	return serveAll(ctx, servers, s.tlsConfig != nil)
}

// serveAll runs every server until ctx is done or one of them stops; then it shuts them all
// down, in parallel, within shutdownTimeout. It returns the first failure, if any.
func serveAll(ctx context.Context, servers []endpoint, useTLS bool) error {
	errc := make(chan error, len(servers))
	for _, e := range servers {
		go func() {
			var err error
			if useTLS {
				err = e.server.ServeTLS(e.ln, "", "") // certificates come from TLSConfig
			} else {
				err = e.server.Serve(e.ln) // Serve closes the listener when it returns
			}
			if errors.Is(err, http.ErrServerClosed) {
				err = nil // stopped by Shutdown
			} else if len(servers) > 1 {
				err = fmt.Errorf("%s server: %w", e.name, err)
			}
			errc <- err
		}()
	}

	var failure error
	stopped := 0
	select {
	case failure = <-errc: // a server failed: the others stop too
		stopped++
	case <-ctx.Done():
	}

	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	shutdownErrs := make([]error, len(servers))
	var wg sync.WaitGroup
	for i, e := range servers {
		wg.Go(func() { shutdownErrs[i] = e.server.Shutdown(shutdownCtx) })
	}
	wg.Wait()
	for ; stopped < len(servers); stopped++ {
		if err := <-errc; failure == nil {
			failure = err
		}
	}
	if failure != nil {
		return failure
	}
	return errors.Join(shutdownErrs...)
}
