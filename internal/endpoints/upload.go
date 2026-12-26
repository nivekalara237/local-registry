package endpoints

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/auth/oidc"
	"github.com/nivekalara237/local-registry/internal/auth/provider"
	"github.com/nivekalara237/local-registry/internal/core"
	regfs "github.com/nivekalara237/local-registry/internal/fs"
	"github.com/nivekalara237/local-registry/internal/progress"
	"github.com/nivekalara237/local-registry/internal/storage"
)

const (
	// DefaultMaxFileSize caps one uploaded file when UploadConfig.MaxFileSize is not set.
	DefaultMaxFileSize int64 = 200 << 20
	// uploadTimeout replaces the default 20 s deadlines on upload routes.
	uploadTimeout = 30 * time.Minute
)

// UploadConfig enables the upload routes. For every limit, 0 means its Default* value and,
// except for MaxFileSize, a negative value disables it. The Default* values of the staging
// limits are in internal/fs.
type UploadConfig struct {
	// Token is the shared secret expected as "Authorization: Bearer <token>".
	// Empty disables uploads (the routes answer 403), unless Auth configures users.
	Token string
	// Auth, when set, configures the other authentication methods, such as Basic users. Its
	// token is ignored: Token is the upload token. A pointer keeps UploadConfig comparable.
	Auth *auth.AuthConfig
	// ProtectReads makes every route but PublicPaths need credentials, like the writes. By
	// default the reads are anonymous. Any authenticated caller may read.
	ProtectReads bool
	// MaxFileSize caps one file in bytes; 0 or less means DefaultMaxFileSize.
	MaxFileSize int64
	// MaxVersionSize caps the bytes staged for one version (413 beyond).
	MaxVersionSize int64
	// MaxVersionFiles caps the files staged for one version (422 beyond).
	MaxVersionFiles int
	// MaxStagingSize caps the bytes staged for all versions together (507 beyond).
	MaxStagingSize int64
	// MinFreeSpace is the disk space, in bytes, an upload must leave free (507 otherwise).
	MinFreeSpace int64
	// StagingTTL is how long a staged version may sit untouched before it is purged.
	// The purge runs while ServeContext serves. It should exceed the 30 min upload timeout.
	StagingTTL time.Duration
	// PartSize is the reference size of a part of an upload session, in bytes; 0 means
	// DefaultPartSize. A session uses a larger part when the file would need more than 10000.
	PartSize int64
	// MaxChunkedFileSize caps one file sent by an upload session; 0 means
	// DefaultMaxChunkedFileSize. MaxFileSize stays the limit of PUT …/files/{name}.
	MaxChunkedFileSize int64
	// MaxOpenSessions caps the upload sessions open at once (429 beyond); 0 means
	// DefaultMaxOpenSessions.
	MaxOpenSessions int
	// SessionTTL is how long an upload session may sit inactive before it is purged; 0 means
	// StagingTTL. It should exceed the 30 min upload timeout, a part may take that long.
	SessionTTL time.Duration
	// PublicURL is the server's address as clients reach it, such as https://registry.example.com
	// behind a reverse proxy. Publishing writes it before each download path in artifacts.json;
	// empty, the paths stay relative (/{product}/artifacts/{version}/files/{name}).
	PublicURL string
	// UIURL is the address of the web interface, ui.public-url followed by ui.base-path, such as
	// https://registry.example.com/ui. A redirect login (auth.type oidc) brings the browser back
	// there, followed by its return_to; empty, back to the return_to on the API itself.
	UIURL string
}

// WithDefaults replaces zero limits by their defaults.
func (cfg UploadConfig) WithDefaults() UploadConfig {
	if cfg.MaxFileSize <= 0 {
		cfg.MaxFileSize = DefaultMaxFileSize
	}
	if cfg.MaxVersionSize == 0 {
		cfg.MaxVersionSize = regfs.DefaultMaxVersionSize
	}
	if cfg.MaxVersionFiles == 0 {
		cfg.MaxVersionFiles = regfs.DefaultMaxVersionFiles
	}
	if cfg.MaxStagingSize == 0 {
		cfg.MaxStagingSize = regfs.DefaultMaxStagingSize
	}
	if cfg.MinFreeSpace == 0 {
		cfg.MinFreeSpace = regfs.DefaultMinFreeSpace
	}
	if cfg.StagingTTL == 0 {
		cfg.StagingTTL = regfs.DefaultStagingTTL
	}
	if cfg.PartSize <= 0 {
		cfg.PartSize = DefaultPartSize
	}
	if cfg.MaxChunkedFileSize <= 0 {
		cfg.MaxChunkedFileSize = DefaultMaxChunkedFileSize
	}
	if cfg.MaxOpenSessions <= 0 {
		cfg.MaxOpenSessions = DefaultMaxOpenSessions
	}
	if cfg.SessionTTL == 0 {
		cfg.SessionTTL = cfg.StagingTTL
	}
	return cfg
}

// limitsWithFileSize is limits with maxFileSize as the per-file limit: an upload session
// allows larger files than PUT.
func (cfg UploadConfig) limitsWithFileSize(maxFileSize int64) regfs.Limits {
	limits := cfg.limits()
	limits.MaxFileSize = maxFileSize
	return limits
}

// limits are the staging quotas of cfg, as the staging budget applies them.
func (cfg UploadConfig) limits() regfs.Limits {
	return regfs.Limits{
		MaxFileSize:     cfg.MaxFileSize,
		MaxVersionSize:  cfg.MaxVersionSize,
		MaxVersionFiles: cfg.MaxVersionFiles,
		MaxStagingSize:  cfg.MaxStagingSize,
	}
}

// uploader serves the upload routes of one registry with one configuration.
type uploader struct {
	reg      *core.Registry
	cfg      UploadConfig
	sessions *sessionRegistry
	// authChain authenticates the write routes; empty, they answer 403.
	authChain auth.Chain
	// loginSessions are the login sessions of the web interface; nil when disabled.
	loginSessions *loginSessions
	// oidc runs the OIDC logins (auth.type oidc); nil without them.
	oidc *oidc.Service
	// checkedRoutes are the patterns whose handler checks the caller itself (see handle, and
	// /whoami): protectReads does not ask them for the read permission.
	checkedRoutes map[string]bool
}

// AddUploadRoutes registers the two-step upload of a release, and the download of its files:
//
//	PUT  /{product}/artifacts/{version}/files/{name}   stream one file into staging
//	POST /{product}/artifacts/{version}/publish        check the staged files and publish them at once
//	GET  /{product}/artifacts/{version}/files/{name}   download a file of a published version
//
// Every version needs a registry.yaml; artifacts.json, metadata.json and the checksums file
// are optional. artifacts.json must be uploaded last: it is refused while a file it lists is
// missing. Publishing rewrites it so that each "path" is the file's GET URL, and keeps the
// uploaded one as artifacts.goreleaser.json.
// A published version is immutable: PUT and POST answer 409 once it exists.
// Every accepted or refused request is recorded in reg.Audit.
// It returns cfg with its defaults applied.
func AddUploadRoutes(reg *core.Registry, cfg UploadConfig) UploadConfig {
	cfg = cfg.WithDefaults()
	zuploader := &uploader{reg: reg, cfg: cfg, sessions: newSessionRegistry(), authChain: newAuthChain(cfg), loginSessions: newLoginSessions(cfg), checkedRoutes: map[string]bool{}}
	zuploader.oidc = newOIDCService(cfg, zuploader.authChain, zuploader.loginSessions)
	// Some authenticators keep state up to date while the server runs, such as the keys of the
	// JWT issuers.
	for _, authenticator := range zuploader.authChain {
		if runner, ok := authenticator.(interface{ Run(ctx context.Context) }); ok {
			reg.Background = append(reg.Background, runner.Run)
		}
	}
	// refusedWith audits and answers a request that failed after authentication; extra adds
	// or replaces fields of the audit event.
	refusedWith := func(w http.ResponseWriter, r *http.Request, event string, err error, extra map[string]any) {
		status, msg := core.ErrorStatus(err)
		if status >= 500 {
			msg = err.Error() // the audit log is private: keep the cause
		}
		fields := map[string]any{
			"product": r.PathValue("product"), "version": r.PathValue("version"), "name": r.PathValue("name"),
			"status": status, "error": msg,
		}
		for k, v := range extra {
			fields[k] = v
		}
		zuploader.record(r, event, fields)
		core.WriteError(w, r, err)
	}
	refused := func(w http.ResponseWriter, r *http.Request, event string, err error) {
		refusedWith(w, r, event, err, nil)
	}
	zuploader.addSessionRoutes(refusedWith)
	zuploader.addWhoAmIRoute()
	zuploader.addLoginSessionRoutes()
	zuploader.addOIDCRoutes()
	if cfg.ProtectReads {
		reg.Guard = zuploader.protectReads
	}

	zuploader.handle("PUT /{product}/artifacts/{version}/files/{name}", auth.PermissionPublish, func(w http.ResponseWriter, r *http.Request) {
		res, err := zuploader.putFile(w, r)
		if err != nil {
			refused(w, r, "upload_refused", err)
			return
		}
		zuploader.record(r, "upload", map[string]any{
			"product": r.PathValue("product"), "version": r.PathValue("version"), "name": res.Name,
			"size": res.Size, "sha256": res.Sha256, "replaced": res.replaced,
		})
		core.WriteJSON(w, http.StatusCreated, res)
	})
	zuploader.handle("POST /{product}/artifacts/{version}/publish", auth.PermissionPublish, func(w http.ResponseWriter, r *http.Request) {
		res, err := zuploader.publish(w, r)
		if err != nil {
			refused(w, r, "publish_refused", err)
			return
		}
		zuploader.record(r, "publish", map[string]any{
			"product": res.Product, "version": res.Version, "latest": res.Latest, "files": res.records,
		})
		core.WriteJSON(w, http.StatusOK, res)
	})
	reg.Mux.HandleFunc("GET /{product}/artifacts/{version}/files/{name}", serveReleaseFile(reg.Layout))
	return cfg
}

// auditAuthFailure records a refused authentication; the token sent is never recorded.
func (s *uploader) auditAuthFailure(r *http.Request, err error) {
	status, msg := core.ErrorStatus(err)
	fields := map[string]any{
		"method": r.Method, "path": r.URL.Path, "status": status, "error": msg,
		"authorization_sent": r.Header.Get("Authorization") != "",
	}
	if reason := refusalReason(err); reason != "" {
		fields["reason"] = reason
	}
	s.reg.Audit.Record(r, "auth_failed", fields)
}

// refusedCredentials is the 401 of refused credentials. The client gets the generic message of
// the HTTPError; the audit log also gets why the authenticator refused them.
type refusedCredentials struct {
	answer *core.HTTPError
	reason string
}

func (e *refusedCredentials) Error() string { return e.answer.Msg }

// Unwrap lets core.ErrorStatus and writeAuthError find the HTTPError.
func (e *refusedCredentials) Unwrap() error { return e.answer }

// refusalReason returns the reason of a refusedCredentials error, or "".
func refusalReason(err error) string {
	var refused *refusedCredentials
	if errors.As(err, &refused) {
		return refused.reason
	}
	return ""
}

// newAuthChain returns the authenticators of the write routes: those of cfg.Auth, with
// cfg.Token as the upload token.
func newAuthChain(cfg UploadConfig) auth.Chain {
	var authConfig auth.AuthConfig
	if cfg.Auth != nil {
		authConfig = *cfg.Auth
	}
	// if cfg.Token != "" {
	// 	authConfig.Type = "token"
	authConfig.Token.Value = cfg.Token
	// }
	chain, err := provider.New(authConfig)
	if err != nil {
		// The command line validates the configuration first; fail closed: the writes answer 403.
		slog.Error("authentication disabled: upload refused", "error", err)
		return nil
	}
	return chain
}

// handle registers next at pattern behind requireAuth(permission).
func (s *uploader) handle(pattern string, permission auth.Permission, next http.HandlerFunc) {
	s.reg.Mux.HandleFunc(pattern, s.requireAuth(permission, next))
	s.checkedRoutes[pattern] = true
}

// requireAuth runs next only for an authenticated caller holding permission, with the caller
// in the request context; it answers 401 or 403 otherwise (see authenticateCaller and allowed).
// The Authorization header, or the session cookie with the anti-CSRF token of its session: a
// page of another site makes the browser send the cookie, but cannot read the token.
func (s *uploader) requireAuth(permission auth.Permission, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r, ok := s.authenticateCaller(w, r)
		if !ok || !s.allowed(w, r, permission) {
			return
		}
		next(w, r)
	}
}

// allowed reports whether the authenticated caller of r holds permission. Otherwise it answers
// 403 and records a permission_denied event, with the caller and the permission missing.
func (s *uploader) allowed(w http.ResponseWriter, r *http.Request, permission auth.Permission) bool {
	principal, _ := auth.PrincipalFromContext(r.Context())
	if principal.Allows(permission) {
		return true
	}
	s.record(r, "permission_denied", map[string]any{
		"method": r.Method, "path": r.URL.Path, "permission": permission, "status": http.StatusForbidden,
	})
	core.WriteError(w, r, core.Errorf(http.StatusForbidden, "permission %s required", permission))
	return false
}

// authenticate checks the caller of a write request. It returns r with the caller in its
// context, or answers 403 (no authentication configured) or 401 (bad or missing credentials),
// records the refusal in the audit log, and returns false.
func (s *uploader) authenticate(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	principal, err := s.authorize(r)
	if err != nil {
		debugRefused(r, err)
		s.auditAuthFailure(r, err)
		s.writeAuthError(w, r, err)
		return r, false
	}
	if _, already := auth.PrincipalFromContext(r.Context()); !already { // a protected read authenticated it first
		debugAuthenticated(r, principal, "authorization header")
	}
	return r.WithContext(auth.WithPrincipal(r.Context(), principal)), true
}

// authorize returns the caller of a write request, or the HTTP error that stops it.
func (s *uploader) authorize(r *http.Request) (*auth.Principal, error) {
	if !s.authChain.Enabled() {
		return nil, core.Errorf(http.StatusForbidden, "upload is disabled: no token configured")
	}
	principal, err := s.authChain.Authenticate(r.Context(), r)
	if err != nil {
		return nil, &refusedCredentials{
			answer: &core.HTTPError{Status: http.StatusUnauthorized, Msg: s.unauthorizedMessage()},
			reason: auth.RefusalReason(err),
		}
	}
	return principal, nil
}

// unauthorizedMessage is the 401 message: the historical one when only the token is accepted.
func (s *uploader) unauthorizedMessage() string {
	if len(s.authChain) == 1 && s.authChain[0].Scheme() == "Bearer" {
		return "invalid or missing bearer token"
	}
	return "invalid or missing credentials: send " + strings.Join(s.schemes(), " or ")
}

// schemes lists the accepted Authorization schemes, such as Basic and Bearer.
func (s *uploader) schemes() []string {
	schemes := make([]string, 0, len(s.authChain))
	for _, authenticator := range s.authChain {
		schemes = append(schemes, authenticator.Scheme())
	}
	return schemes
}

// record writes an audit event of an authenticated request, with the caller (see callerFields).
func (s *uploader) record(r *http.Request, event string, fields map[string]any) {
	for key, value := range callerFields(r) {
		fields[key] = value
	}
	s.reg.Audit.Record(r, event, fields)
}

// callerFields names the caller of r in the audit log: token_id for the upload token, as
// before; principal ("basic:alice", "oauth2:<issuer>:<sub>") for a user, with the email of a JWT
// when it holds one. Never a secret.
func callerFields(r *http.Request) map[string]any {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		return nil
	}
	if principal.Method == auth.AuthMethodToken {
		return map[string]any{"token_id": principal.TokenID}
	}
	fields := map[string]any{"principal": principal.Subject}
	if principal.Email != "" {
		fields["email"] = principal.Email
	}
	return fields
}

// publishedBy is the publishedBy of release.json: the token_id of the upload token, or the
// subject of a user ("basic:alice").
func publishedBy(r *http.Request) string {
	principal, ok := auth.PrincipalFromContext(r.Context())
	switch {
	case !ok:
		return ""
	case principal.Method == auth.AuthMethodToken:
		return principal.TokenID
	default:
		return principal.Subject
	}
}

// writeAuthError answers a refused authentication, with one WWW-Authenticate challenge per
// accepted scheme on a 401. To the web interface in session mode, the only challenge is
// Session: a Basic challenge would make the browser show its own login window.
func (s *uploader) writeAuthError(w http.ResponseWriter, r *http.Request, err error) {
	var he *core.HTTPError
	if errors.As(err, &he) && he.Status == http.StatusUnauthorized {
		if s.loginSessions != nil && r.Header.Get(UIRequestHeader) == UIRequestValue {
			w.Header().Set("WWW-Authenticate", sessionChallenge)
			core.WriteError(w, r, err)
			return
		}
		for _, challenge := range s.authChain.Challenges() {
			w.Header().Add("WWW-Authenticate", challenge)
		}
	}
	core.WriteError(w, r, err)
}

// extendDeadlines lets a long upload outlive the default per-request write deadline.
func extendDeadlines(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	deadline := time.Now().Add(uploadTimeout)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline)
}

// target validates product and version and returns the published and staging directories.
func (s *uploader) target(r *http.Request) (product, version, final, staging string, err error) {
	product, version = r.PathValue("product"), r.PathValue("version")
	if !core.ValidName(product) || !core.ValidName(version) || version == "latest" {
		return "", "", "", "", core.Errorf(http.StatusBadRequest, "invalid product or version name")
	}
	if reservedProduct(product) {
		return "", "", "", "", core.Errorf(http.StatusBadRequest, "product name %s is reserved", product)
	}
	if reservedFile(version) { // its directory would take the place of a product file
		return "", "", "", "", core.Errorf(http.StatusBadRequest, "version name %s is reserved", version)
	}
	l := s.reg.Layout
	if final, err = l.VersionKey(product, version); err != nil {
		return "", "", "", "", err
	}
	if staging, err = l.StagingKey(product, version); err != nil {
		return "", "", "", "", err
	}
	return product, version, final, staging, nil
}

// isPublished reports whether the version in final is published: its release.json exists. On a
// store with directories (the disk), the version directory alone counts too: versions published
// before release.json existed have none, and a rename cannot replace it. On an object store,
// files without release.json are the leftovers of an interrupted publication, not a version.
func isPublished(ctx context.Context, store storage.AbstractBackend, final string) (bool, error) {
	ok, err := storage.Exists(ctx, store, path.Join(final, releaseFile))
	if err != nil || ok || !store.Caps().AtomicRename {
		return ok, err
	}
	return storage.DirExists(ctx, store, final)
}

func errPublished(product, version string) error {
	return core.Errorf(http.StatusConflict, "version %s/%s is already published and cannot be changed", product, version)
}

type putResult struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Sha256 string `json:"sha256"`

	replaced bool // a staged file of the same name was overwritten
}

func (s *uploader) putFile(w http.ResponseWriter, r *http.Request) (*putResult, error) {
	cfg := s.cfg
	ctx := r.Context()
	l := s.reg.Layout
	store := l.Store()
	product, version, final, staging, err := s.target(r)
	if err != nil {
		return nil, err
	}
	name := r.PathValue("name")
	if !core.ValidName(name) {
		return nil, core.Errorf(http.StatusBadRequest, "invalid file name: use [A-Za-z0-9._-] only")
	}
	if name != artifactsFile && reservedFile(name) {
		return nil, core.Errorf(http.StatusBadRequest, "%s is reserved: publishing writes it", name)
	}
	if published, err := isPublished(ctx, store, final); err != nil || published {
		if err != nil {
			return nil, err
		}
		return nil, errPublished(product, version)
	}
	b, err := regfs.UploadBudget(ctx, cfg.limits(), l, product, version, staging, name)
	if err != nil {
		return nil, err
	}
	if r.ContentLength > b.Limit {
		return nil, b.TooLarge
	}
	tmpDir := l.UploadTmpDir()
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, err
	}
	need := r.ContentLength
	if need < 0 { // chunked: assume the worst the budget allows
		need = b.Limit
	}
	if err := regfs.CheckFreeSpace(cfg.MinFreeSpace, tmpDir, need); err != nil {
		return nil, err
	}
	extendDeadlines(w)

	tmp, err := os.CreateTemp(tmpDir, "upload-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed into staging
	defer tmp.Close()

	h := sha256.New()
	file := path.Join(product, version, name)
	tr := progress.Start(ctx, "upload", "client", "disk", file, r.ContentLength)
	size, err := io.Copy(io.MultiWriter(tmp, h, tr), http.MaxBytesReader(w, r.Body, b.Limit))
	tr.Done(err)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return nil, b.TooLarge
		}
		return nil, fmt.Errorf("reading upload body: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if want := r.Header.Get("X-Checksum-Sha256"); want != "" && !strings.EqualFold(want, sum) {
		return nil, core.Errorf(http.StatusUnprocessableEntity, "sha256 mismatch: got %s, X-Checksum-Sha256 says %s", sum, want)
	}
	switch name {
	case productFile:
		if err := checkUploadedProductFile(tmp.Name(), size); err != nil {
			return nil, err
		}
	case changelogFile:
		if err := checkUploadedChangelog(tmp.Name(), size); err != nil {
			return nil, err
		}
	}
	return s.stageFile(ctx, product, version, final, staging, name, tmp.Name(), size, sum, cfg.MaxFileSize)
}

// stageFile moves the verified local file at localPath, of fileSize bytes and fileSha256 sum,
// into the staging of product/version under fileName. It is the one path into staging, shared
// by PUT …/files/{name} and the completion of an upload session. maxFileSize is the per-file
// limit of the quotas, checked again under the upload lock with the other quotas: uploads may
// have landed meanwhile. On disk, localPath is renamed into staging; on an object store, it is
// sent to a part key before the lock, then copied into place server-side.
func (s *uploader) stageFile(ctx context.Context, product, version, finalKey, stagingKey, fileName, localPath string,
	fileSize int64, fileSha256 string, maxFileSize int64) (*putResult, error) {
	l := s.reg.Layout
	store, stagingStore := l.Store(), l.Staging()
	file := path.Join(product, version, fileName)
	opts := storage.PutOptions{Sha256: fileSha256}

	// Sending the file to an object store takes as long as the upload itself: it goes to a part
	// key before the lock, so other uploads and publications go on meanwhile. Under the lock,
	// it is only copied into place, server-side. On disk, the move into staging is a rename.
	part := ""
	if !stagingStore.Caps().AtomicRename {
		part = path.Join(l.UploadPartsKey(), rand.Text())
		if err := putLocalFile(ctx, stagingStore, part, file, localPath, fileSize, opts); err != nil {
			return nil, err
		}
		defer func() { _ = stagingStore.Delete(context.WithoutCancel(ctx), part) }()
	}

	lockUpload(ctx, s.reg, "upload", file)
	defer s.reg.UploadMu.Unlock()
	if published, err := isPublished(ctx, store, finalKey); err != nil || published {
		if err != nil {
			return nil, err
		}
		return nil, errPublished(product, version)
	}
	// Other uploads may have landed while this one streamed: check the quotas again, for good.
	budget, err := regfs.UploadBudget(ctx, s.cfg.limitsWithFileSize(maxFileSize), l, product, version, stagingKey, fileName)
	if err != nil {
		return nil, err
	}
	if fileSize > budget.Limit {
		return nil, budget.TooLarge
	}
	if fileName == artifactsFile {
		if err := checkUploadedArtifacts(ctx, stagingStore, localPath, stagingKey, fileSize); err != nil {
			return nil, err
		}
		// Left by a publish that failed after its rewrite: it would shadow this upload.
		if err := stagingStore.Delete(ctx, path.Join(stagingKey, originalArtifactsFile)); err != nil {
			return nil, err
		}
		l.StagingUsage().Remove(stagingKey, originalArtifactsFile)
	}
	destination := path.Join(stagingKey, fileName)
	replaced, err := storage.Exists(ctx, stagingStore, destination)
	if err != nil {
		return nil, err
	}

	if part != "" {
		err = stagingStore.Copy(ctx, part, destination)
	} else {
		err = stagingStore.PutFile(ctx, destination, localPath, opts)
	}
	if err != nil {
		l.StagingUsage().Reset() // the file may be half there: list it again
		return nil, err
	}
	l.StagingUsage().Set(stagingKey, fileName, fileSize)
	slog.DebugContext(ctx, "upload staged", "file", file, "size", fileSize, "replaced", replaced)

	return &putResult{Name: fileName, Size: fileSize, Sha256: fileSha256, replaced: replaced}, nil
}

type publishResult struct {
	Product string   `json:"product"`
	Version string   `json:"version"`
	Files   []string `json:"files"`
	Latest  bool     `json:"latest"`

	records []fileRecord // for the audit log
}

// fileRecord is one published file as the audit log keeps it.
type fileRecord struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Sha256 string `json:"sha256"`
}

// checkUploadedArtifacts checks an artifacts.json being uploaded to staging: every file it
// publishes must already be there, with its sha256.
func checkUploadedArtifacts(ctx context.Context, b storage.AbstractBackend, file, staging string, size int64) error {
	if size > maxArtifactsSize {
		return unprocessable("artifacts.json is larger than %d MiB", maxArtifactsSize>>20)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	_, err = checkArtifacts(ctx, b, staging, data, nil)
	return err
}

func (s *uploader) publish(w http.ResponseWriter, r *http.Request) (*publishResult, error) {
	cfg := s.cfg
	contx := r.Context()
	layout := s.reg.Layout
	store, stagingStore := layout.Store(), layout.Staging()
	product, version, final, staging, err := s.target(r)
	if err != nil {
		return nil, err
	}
	latest := false
	if v := r.URL.Query().Get("latest"); v != "" {
		if latest, err = strconv.ParseBool(v); err != nil {
			return nil, core.Errorf(http.StatusBadRequest, "latest must be true or false")
		}
	}
	extendDeadlines(w) // hashing every staged file can take a while

	lockUpload(contx, s.reg, "publish", path.Join(product, version))
	defer s.reg.UploadMu.Unlock()
	// Publishing changes the staging and, once promoted, the product: forget what is known of
	// both, after the last write (deferred calls run last in, first out).
	defer layout.Cache().Invalidate()
	defer layout.StagingUsage().Reset()

	if published, err := isPublished(contx, store, final); err != nil || published {
		if err != nil {
			return nil, err
		}
		return nil, errPublished(product, version)
	}
	entries, err := stagingStore.List(contx, staging)
	if errors.Is(err, storage.ErrNotExist) {
		return nil, core.Errorf(http.StatusNotFound, "nothing uploaded for %s/%s", product, version)
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir {
			files = append(files, e.Name)
		}
	}
	sums, checksums, err := checkRelease(contx, stagingStore, staging, version, files)
	if err != nil {
		return nil, err
	}
	hasArtifacts := slices.Contains(files, artifactsFile)
	var published []artifact
	if hasArtifacts {
		if published, files, err = rewriteStagedArtifacts(contx, stagingStore, cfg, staging, product, version, files, sums); err != nil {
			return nil, err
		}
	}
	// Without a checksums file, publishing writes one, once every check has passed.
	var generated []byte
	if checksums == "" {
		checksums, generated = checksumsFile, writeChecksums(files, sums)
		sums[checksums] = hexSha256(generated)
		files = append(files, checksums)
		slices.Sort(files)
	}
	arts := published
	switch {
	case !hasArtifacts:
		arts = inferArtifacts(files, checksums)
	case generated != nil:
		arts = append(slices.Clone(published), artifact{Name: checksums, Type: "Checksum"})
	}
	if !slices.ContainsFunc(arts, func(a artifact) bool { return artifactKinds[a.Type] != "" }) {
		return nil, unprocessable("no artifact to publish: upload at least one file besides %s", productFile)
	}
	if files, err = s.writeRelease(contx, stagingStore, staging, product, version, publishedBy(r), arts, files, sums); err != nil {
		return nil, err
	}
	if generated != nil {
		if err := putBytes(contx, stagingStore, path.Join(staging, checksums), generated); err != nil {
			return nil, err
		}
	}
	records := make([]fileRecord, 0, len(files))
	for _, f := range files {
		info, err := stagingStore.Stat(contx, path.Join(staging, f))
		if err != nil {
			return nil, err
		}
		records = append(records, fileRecord{Name: f, Size: info.Size, Sha256: sums[f]})
	}

	slog.DebugContext(contx, "publish checked", "product", product, "version", version, "files", len(files))
	known := make(map[string]storage.Info, len(records))
	for _, r := range records {
		known[r.Name] = storage.Info{Size: r.Size, Sha256: r.Sha256}
	}
	if err := storage.Promote(contx, stagingStore, staging, store, final, files, known, releaseFile); err != nil {
		if generated != nil { // a later publish must not take it for an uploaded one
			_ = stagingStore.Delete(contx, path.Join(staging, checksums))
		}
		return nil, err
	}

	productDir := path.Dir(final)
	if latest {
		if err := setLatest(contx, productDir, final, hasArtifacts, store); err != nil {
			return nil, fmt.Errorf("version published but latest not updated: %w", err)
		}
	}
	if err := writeIndex(contx, layout, product); err != nil {
		return nil, fmt.Errorf("version published but %s not updated: %w", indexFile, err)
	}
	slog.DebugContext(contx, "publish done", "product", product, "version", version, "files", len(files), "latest", latest)
	return &publishResult{Product: product, Version: version, Files: files, Latest: latest, records: records}, nil
}

// setLatest makes the published version in final the latest of the product in productDir:
// <product>/release.json is its release.json, and <product>/artifacts.json its artifacts.json,
// or no file when it has none. release.json, the mark LatestVersion reads, is written last.
func setLatest(ctx context.Context, productDir, final string, hasArtifacts bool, backend storage.AbstractBackend) error {
	latestArtifacts := path.Join(productDir, artifactsFile)
	if hasArtifacts {
		if err := backend.Copy(ctx, path.Join(final, artifactsFile), latestArtifacts); err != nil {
			return err
		}
	} else if err := backend.Delete(ctx, latestArtifacts); err != nil {
		return err
	}
	return backend.Copy(ctx, path.Join(final, releaseFile),
		path.Join(productDir, releaseFile))
}

// writeChecksums is the checksums file of files, as goreleaser writes it: one
// "<sha256>  <name>" line per file that needs one, by name.
func writeChecksums(files []string, sums map[string]string) []byte {
	var b strings.Builder
	for _, f := range files {
		if !unchecked(f) {
			fmt.Fprintf(&b, "%s  %s\n", sums[f], f)
		}
	}
	return []byte(b.String())
}

// unchecked files carry no line in the checksums file: the files the server writes, the metadata,
// the product file, the changelog and the signatures of the checksums.
func unchecked(name string) bool {
	return reservedFile(name) || name == metadataFile || name == productFile || name == changelogFile ||
		strings.HasSuffix(name, ".sig") || strings.HasSuffix(name, ".pem") || strings.HasSuffix(name, ".sigstore.json")
}

// checkRelease refuses (422) a staged release whose files do not agree: registry.yaml is
// required; the checksums file, artifacts.json and metadata.json are checked when they are
// there. It returns the sha256 of every file, and the name of the checksums file ("" for none).
func checkRelease(ctx context.Context, b storage.AbstractBackend, dir, version string, files []string) (map[string]string, string, error) {
	var checksums string
	for _, f := range files {
		if strings.HasSuffix(strings.ToLower(f), "checksums.txt") {
			if checksums != "" {
				return nil, "", unprocessable("several checksums files: %s and %s", checksums, f)
			}
			checksums = f
		}
	}
	if !slices.Contains(files, productFile) {
		return nil, "", unprocessable("%s not uploaded: every version needs its product card", productFile)
	}

	sums := make(map[string]string, len(files))
	for _, f := range files {
		got, err := fileSha256(ctx, b, path.Join(dir, f))
		if err != nil {
			return nil, "", err
		}
		sums[f] = got
	}
	if checksums != "" {
		listed, err := readChecksums(ctx, b, path.Join(dir, checksums))
		if err != nil {
			return nil, "", unprocessable("%s: %v", checksums, err)
		}
		for _, f := range files {
			if f == checksums || unchecked(f) {
				continue
			}
			want, ok := listed[f]
			if !ok {
				return nil, "", unprocessable("%s is not listed in %s", f, checksums)
			}
			if !strings.EqualFold(sums[f], want) {
				return nil, "", unprocessable("%s: sha256 is %s but %s says %s", f, sums[f], checksums, want)
			}
		}
	}

	if slices.Contains(files, metadataFile) {
		raw, err := b.Get(ctx, path.Join(dir, metadataFile))
		if err != nil {
			return nil, "", err
		}
		var meta struct {
			Tag     string `json:"tag"`
			Version string `json:"version"`
		}
		if err := json.Unmarshal(raw, &meta); err != nil {
			return nil, "", unprocessable("metadata.json is not valid JSON")
		}
		if meta.Tag == "" && meta.Version == "" {
			return nil, "", unprocessable("metadata.json has neither tag nor version")
		}
		if version != meta.Tag && version != meta.Version && version != "v"+meta.Version {
			return nil, "", unprocessable("metadata.json describes %s (version %s), not %s", meta.Tag, meta.Version, version)
		}
	}
	return sums, checksums, nil
}

// readChecksums parses "<sha256>  <name>" lines, as written by goreleaser and sha256sum.
func readChecksums(ctx context.Context, b storage.AbstractBackend, path string) (map[string]string, error) {
	f, err := b.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	sums := map[string]string{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 || len(fields[0]) != sha256.Size*2 {
			return nil, fmt.Errorf("line %d is not \"<sha256>  <name>\"", n)
		}
		sums[strings.TrimPrefix(fields[1], "*")] = fields[0]
	}
	return sums, sc.Err()
}

// fileSha256 is the hex SHA-256 of key in b. A backend that knows it (S3, for an object written
// by the server) answers it with Stat; otherwise the object is read and hashed, with its
// progress at the debug level.
func fileSha256(ctx context.Context, b storage.AbstractBackend, path string) (string, error) {
	info, err := b.Stat(ctx, path)
	if err != nil {
		return "", err
	}
	if info.Sha256 != "" {
		return info.Sha256, nil
	}
	f, err := b.Open(ctx, path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	start := time.Now()
	h := sha256.New()
	tr := progress.Start(ctx, "sha256", storage.Name(b), "server", path, info.Size)
	_, err = io.Copy(h, progress.Reader(tr, f))
	tr.Done(err)
	if err != nil {
		return "", err
	}
	slog.DebugContext(ctx, "sha256 computed", "key", path, "size", info.Size, "duration", time.Since(start))
	return hex.EncodeToString(h.Sum(nil)), nil
}

// rewriteStagedArtifacts checks the staged artifacts.json against the staged files, then
// replaces it by its rewritten form and keeps the uploaded one as artifacts.goreleaser.json.
// It returns the published entries and the staged file names, and updates sums to match.
func rewriteStagedArtifacts(ctx context.Context, b storage.AbstractBackend, cfg UploadConfig, staging, product, version string, files []string, sums map[string]string) ([]artifact, []string, error) {
	// An artifacts.goreleaser.json in staging was left by a publish that failed after its
	// rewrite (uploading artifacts.json removes it): it is the uploaded artifacts.json.
	original := path.Join(staging, originalArtifactsFile)
	source := path.Join(staging, artifactsFile)
	hadOriginal := slices.Contains(files, originalArtifactsFile)
	if hadOriginal {
		source = original
	}
	if info, err := b.Stat(ctx, source); err != nil {
		return nil, nil, err
	} else if info.Size > maxArtifactsSize {
		return nil, nil, unprocessable("artifacts.json is larger than %d MiB", maxArtifactsSize>>20)
	}
	data, err := b.Get(ctx, source)
	if err != nil {
		return nil, nil, err
	}
	published, err := checkArtifacts(ctx, b, staging, data, sums)
	if err != nil {
		return nil, nil, err
	}
	listed := map[string]bool{artifactsFile: true, originalArtifactsFile: true, releaseFile: true,
		metadataFile: true, productFile: true, changelogFile: true}
	for _, a := range published {
		listed[a.Name] = true
	}
	for _, f := range files {
		if !listed[f] {
			return nil, nil, unprocessable("%s is uploaded but artifacts.json does not list it", f)
		}
	}

	rewritten, err := rewriteArtifacts(published, releaseFilesURL(cfg.PublicURL, product, version))
	if err != nil {
		return nil, nil, err
	}
	if !hadOriginal {
		if err := putBytes(ctx, b, original, data); err != nil {
			return nil, nil, err
		}
		files = append(files, originalArtifactsFile)
		slices.Sort(files)
	}
	if err := putBytes(ctx, b, path.Join(staging, artifactsFile), rewritten); err != nil {
		return nil, nil, err
	}
	sums[originalArtifactsFile] = hexSha256(data)
	sums[artifactsFile] = hexSha256(rewritten)
	return published, files, nil
}

func hexSha256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// writeRelease writes release.json into staging, from the staged files and the published
// entries (of artifacts.json, or inferred). It returns the staged file names and updates sums to match.
func (s *uploader) writeRelease(ctx context.Context, b storage.AbstractBackend, staging, product, version, publisher string, published []artifact, files []string, sums map[string]string) ([]string, error) {
	doc, err := buildRelease(ctx, releaseInput{
		dir: staging, product: product, version: version,
		filesURL: releaseFilesURL(s.cfg.PublicURL, product, version),
		tokenID:  publisher, now: time.Now(), published: published, sums: sums,
		store: b,
	})
	if err != nil {
		return nil, err
	}
	data, err := encodeDocument(doc)
	if err != nil {
		return nil, err
	}
	if err := putBytes(ctx, b, path.Join(staging, releaseFile), data); err != nil {
		return nil, err
	}
	if !slices.Contains(files, releaseFile) { // else left by a publish that failed later
		files = append(files, releaseFile)
		slices.Sort(files)
	}
	sums[releaseFile] = hexSha256(data)
	return files, nil
}

// putLocalFile writes the local file at localPath, size bytes, to key of b; unlike PutFile, it
// keeps localPath. file names the upload in the progress written at the debug level.
func putLocalFile(ctx context.Context, b storage.AbstractBackend, key, file, localPath string, size int64, opts storage.PutOptions) error {
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer f.Close()
	tr := progress.Start(ctx, "upload", "disk", storage.Name(b), file, size)
	err = b.Put(ctx, key, progress.Reader(tr, f), size, opts)
	tr.Done(err)
	return err
}

// lockUpload takes reg.UploadMu for op on what, and writes at the debug level how long it waited.
func lockUpload(ctx context.Context, reg *core.Registry, op, what string) {
	start := time.Now()
	reg.UploadMu.Lock()
	slog.DebugContext(ctx, "upload lock acquired", "op", op, "target", what, "waited", time.Since(start))
}

// putBytes replaces key of b with data, atomically.
func putBytes(ctx context.Context, b storage.AbstractBackend, key string, data []byte) error {
	return b.Put(ctx, key, bytes.NewReader(data), int64(len(data)), storage.PutOptions{Sha256: hexSha256(data)})
}
