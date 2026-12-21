package cli

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cast"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"

	localregistry "github.com/nivekalara237/local-registry"
	"github.com/nivekalara237/local-registry/internal/auth"
)

// envPrefix prefixes every environment variable: --max-upload-mb is LOCAL_REGISTRY_MAX_UPLOAD_MB.
const envPrefix = "LOCAL_REGISTRY"

// tokenKey is the only setting with no flag: a flag would show the secret in ps.
const tokenKey = "upload-token"

// minStagingTTL keeps the purge away from uploads still streaming (they may take 30 min).
const minStagingTTL = time.Hour

type arguments struct {
	port        int
	addr        string
	absAsset    string
	maxUploadMB int64
	uploadToken string
	tlsCert     string
	tlsKey      string

	maxVersionMB    int64
	maxVersionFiles int
	maxStagingMB    int64
	minFreeMB       int64
	stagingTTL      time.Duration
	auditLog        string

	// upload sessions: a large file sent in parts
	uploadPartMB       int64
	maxChunkedUploadMB int64
	maxUploadSessions  int
	uploadSessionTTL   time.Duration // 0: staging-ttl
	publicURL          string

	protectReads  bool   // --anonymous-read=false: every read needs credentials (zero value: anonymous reads)
	generateToken bool   // --disable-generate-token=false
	tokenSource   string // where a configured token comes from, for the warning
	debug         bool   // debug messages on stderr: storage operations, transfer progress

	storage storageArguments
	ui      uiArguments
	// auth is the auth section of the configuration file; its token is uploadToken.
	auth auth.AuthConfig
	// corsOrigins are the browser origins allowed to read the API: cors.allowed-origins, else
	// the web interface's own origin when it runs, else none.
	corsOrigins []string
}

// uiArguments configure the web interface. Only the configuration file sets them (ui.*),
// apart from --disable-ui.
type uiArguments struct {
	disabled  bool   // --disable-ui
	enable    bool   // ui.enable (default true)
	enableSet bool   // ui.enable is written in the configuration file
	host      string // ui.host (default: address)
	port      int    // ui.port (default 3000)
	basePath  string // ui.base-path: path the interface is served under, such as /registry ("" for the root)
	publicURL string // ui.public-url: origin of the interface in the browser
	apiURL    string // ui.api-url: address of the API given to the interface

	// active tells whether the interface server starts; reason says why, for the logs.
	active bool
	reason string
}

type storageArguments struct {
	stype     string // disk | s3
	staging   string // local | remote: where uploads wait for their publication
	bucket    string
	prefix    string // prepended to every key in the bucket
	downloads string // proxy (the server streams the files) | redirect (302 to signed URLs)
	signedTTL time.Duration
	cacheTTL  time.Duration
	s3        struct {
		region         string
		endpoint       string
		publicEndpoint string // endpoint of the signed URLs, when clients reach the bucket elsewhere
		pathStyle      bool
	}
	/*microsoft struct {
		container string
	}
	openstack struct {
		container string
		region    string
	}
	alibaba struct {
		endpoint string
	}
	tencent struct {
		endpoint string
	}
	oracle struct {
		compartmentId string
	}*/
}

// limit turns a command-line value where 0 means "no limit" into an UploadConfig value,
// where 0 means "default" and a negative value means "no limit".
func limit[T int | int64 | time.Duration](v T) T {
	if v == 0 {
		return -1
	}
	return v
}

// args is the configuration the route handlers read.
var args arguments

// usageError is a bad command line or configuration: the process exits with status 2.
type usageError struct{ error }

func (e usageError) Unwrap() error { return e.error }

func usagef(format string, a ...any) error {
	return usageError{fmt.Errorf(format, a...)}
}

// addFlags declares every setting. Each usage line ends with its environment variable.
func addFlags(fs *pflag.FlagSet) {
	fs.String("config", "", "YAML configuration file")
	fs.String("asset-path", "", "directory holding bin.local/assets (required)")
	fs.String("address", "localhost", "address to listen on")
	fs.Int("port", 8077, "port to listen on")
	fs.String("tls-cert", "", "PEM certificate (chain) file: serve HTTPS only (requires --tls-key)")
	fs.String("tls-key", "", "PEM private key file (requires --tls-cert)")
	fs.Int64("max-upload-mb", localregistry.DefaultMaxFileSize>>20, "largest file accepted by upload, in MiB")
	fs.Int64("max-version-mb", localregistry.DefaultMaxVersionSize>>20, "bytes staged per version, in MiB (0: no limit)")
	fs.Int("max-version-files", localregistry.DefaultMaxVersionFiles, "files staged per version (0: no limit)")
	fs.Int64("max-staging-mb", localregistry.DefaultMaxStagingSize>>20, "bytes staged for all versions, in MiB (0: no limit)")
	fs.Int64("min-free-mb", localregistry.DefaultMinFreeSpace>>20, "disk space an upload must leave free, in MiB (0: no check)")
	fs.Duration("staging-ttl", localregistry.DefaultStagingTTL, "purge staged versions untouched for this long, at least 1h (0: never)")
	fs.Int64("upload-part-mb", localregistry.DefaultPartSize>>20, "part size of an upload session (a large file sent in parts), in MiB")
	fs.Int64("max-chunked-upload-mb", localregistry.DefaultMaxChunkedFileSize>>20, "largest file accepted by an upload session, in MiB (max-upload-mb stays the limit of a simple upload)")
	fs.Int("max-upload-sessions", localregistry.DefaultMaxOpenSessions, "upload sessions open at once (429 beyond)")
	fs.Duration("upload-session-ttl", 0, "purge upload sessions inactive for this long, at least 1h (0: as staging-ttl)")
	fs.String("audit-log", "", "audit log file (default <asset-path>/bin.local/audit.log)")
	fs.String("public-url", "", "address clients reach the server at, e.g. https://registry.example.com: published artifacts.json paths become absolute URLs under it (default: relative paths)")
	fs.Bool("disable-generate-token", true, "with =false, generate a random upload token at startup and print it on stdout only, unless a token is configured")
	fs.Bool("debug", false, "write debug messages on stderr: storage operations, upload and download progress (never in the audit log)")
	fs.Bool("anonymous-read", true, "let anyone read the registry; false: every route but /healthz, /livez, /capabilities and /registry/json-schema needs the credentials of a writer")
	fs.Bool("disable-ui", false, "do not start the web interface, even when this binary holds it (its settings are ui.* in the config file)")

	fs.String("storage-type", "disk", "where published versions are stored: disk (the asset path) or s3 (a bucket)")
	fs.String("storage-staging", "", "where uploads wait for their publication: local (the asset path) or remote (the storage of storage-type); default local for disk, remote for s3")
	fs.String("storage-bucket", "", "bucket of storage-type s3 (required with it)")
	fs.String("storage-prefix", "", "key prefix inside the bucket, such as registry/ (default: none)")
	fs.Duration("storage-cache-ttl", localregistry.DefaultCacheTTL, "how long the product list and indexes read from a bucket are kept in memory; 0: not cached (the disk is never cached)")
	fs.String("storage-downloads", "proxy", "how files are downloaded from a bucket: proxy (the server streams them) or redirect (302 to a signed URL of the bucket)")
	fs.Duration("storage-signed-url-ttl", 5*time.Minute, "with storage-downloads redirect, how long a signed URL is valid, from 1m to 168h")
	fs.Bool("storage-s3-path-style", false, "address the bucket as <endpoint>/<bucket> (MinIO and some compatible stores)")
	fs.String("storage-s3-endpoint", "", "S3-compatible endpoint, such as http://minio:9000 (default: AWS)")
	fs.String("storage-s3-public-endpoint", "", "endpoint written in signed URLs, when clients reach the bucket at another address than the server (default: storage-s3-endpoint)")
	fs.String("storage-s3-region", "", "region of the bucket, such as eu-west-3 (default: AWS_REGION or the AWS profile)")

	fs.SortFlags = false
	fs.VisitAll(func(f *pflag.Flag) {
		f.Usage += " [env " + envName(f.Name) + "]"
	})
}

func envName(key string) string {
	return envPrefix + "_" + strings.ToUpper(strings.ReplaceAll(key, "-", "_"))
}

// fileOnlyKeys are the settings only a configuration file holds: no flag, no variable.
var fileOnlyKeys = []string{"ui.enable", "ui.host", "ui.port", "ui.base-path", "ui.public-url", "ui.api-url", "cors.allowed-origins"}

// defaultUIPort is the port of the web interface.
const defaultUIPort = 3000

// fileKeys are the settings a configuration file may hold: every flag but --config, the
// token, and the file-only settings.
func fileKeys(fs *pflag.FlagSet) []string {
	keys := append([]string{tokenKey}, fileOnlyKeys...)
	fs.VisitAll(func(f *pflag.Flag) {
		if f.Name != "config" && f.Name != "help" {
			keys = append(keys, f.Name)
		}
	})
	return keys
}

// loadConfig resolves and validates the settings: flags, then LOCAL_REGISTRY_* variables,
// then the --config file, then defaults. Any problem is a usageError.
func loadConfig(v *viper.Viper, fs *pflag.FlagSet, stderr io.Writer) (arguments, error) {
	var a arguments
	v.SetEnvPrefix(envPrefix)
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	v.AutomaticEnv()
	if err := v.BindPFlags(fs); err != nil {
		return a, err
	}

	file, err := expandPath(v.GetString("config"))
	if err != nil {
		return a, usagef("config: %v", err)
	}
	if file != "" {
		v.SetConfigFile(file)
		v.SetConfigType("yaml")
		if err := v.ReadInConfig(); err != nil {
			return a, usagef("config file %s: %v", file, err)
		}
		known := fileKeys(fs)
		for _, k := range v.AllKeys() {
			if v.InConfig(k) && !slices.Contains(known, k) && !isAuthFileKey(k) {
				return a, usagef("config file %s: unknown setting %q", file, k)
			}
		}
	}

	// Typed reads that fail loudly: viper's plain getters turn "abc" into 0 without a word.
	var errs []error
	str := func(key string) string {
		s, err := cast.ToStringE(v.Get(key))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %v", key, err))
		}
		return s
	}
	i64 := func(key string) int64 {
		n, err := cast.ToInt64E(v.Get(key))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %q is not a whole number", key, v.Get(key)))
		}
		return n
	}
	boolean := func(key string) bool {
		b, err := cast.ToBoolE(v.Get(key))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %v", key, err))
		}
		return b
	}
	// path also expands $VAR, ${VAR} and a leading ~: a value from the config file, a systemd
	// unit or a single-quoted argument never went through a shell.
	path := func(key string) string {
		p, err := expandPath(str(key))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %v", key, err))
		}
		return p
	}
	a.absAsset = path("asset-path")
	a.addr = str("address")
	a.port = int(i64("port"))
	a.tlsCert = path("tls-cert")
	a.tlsKey = path("tls-key")
	a.maxUploadMB = i64("max-upload-mb")
	a.maxVersionMB = i64("max-version-mb")
	a.maxVersionFiles = int(i64("max-version-files"))
	a.maxStagingMB = i64("max-staging-mb")
	a.minFreeMB = i64("min-free-mb")
	a.auditLog = path("audit-log")
	a.publicURL = str("public-url")
	a.uploadToken = str(tokenKey)
	if a.uploadToken != "" {
		a.tokenSource = source(v, fs, tokenKey)
	}
	if a.auth, err = loadAuth(v); err != nil {
		return a, err
	}
	if a.uploadToken, a.tokenSource, err = resolveAuthToken(v, a.uploadToken, a.tokenSource, a.auth); err != nil {
		return a, err
	}
	warnReadableSecrets(v, a, stderr)
	disableGen, err := cast.ToBoolE(v.Get("disable-generate-token"))
	if err != nil {
		errs = append(errs, fmt.Errorf("disable-generate-token: %q is not true or false", v.Get("disable-generate-token")))
	}
	a.generateToken = !disableGen
	a.debug = boolean("debug")
	a.protectReads = !boolean("anonymous-read")
	ttl, err := cast.ToDurationE(v.Get("staging-ttl"))
	if err != nil {
		errs = append(errs, fmt.Errorf("staging-ttl: %q is not a duration such as 90m or 24h", v.Get("staging-ttl")))
	}
	a.stagingTTL = ttl
	a.uploadPartMB = i64("upload-part-mb")
	a.maxChunkedUploadMB = i64("max-chunked-upload-mb")
	a.maxUploadSessions = int(i64("max-upload-sessions"))
	sessionTTL, err := cast.ToDurationE(v.Get("upload-session-ttl"))
	if err != nil {
		errs = append(errs, fmt.Errorf("upload-session-ttl: %q is not a duration such as 24h", v.Get("upload-session-ttl")))
	}
	a.uploadSessionTTL = sessionTTL
	a.storage.stype = str("storage-type")
	a.storage.staging = str("storage-staging")
	a.storage.bucket = str("storage-bucket")
	a.storage.prefix = str("storage-prefix")
	a.storage.downloads = str("storage-downloads")
	cacheTTL, err := cast.ToDurationE(v.Get("storage-cache-ttl"))
	if err != nil {
		errs = append(errs, fmt.Errorf("storage-cache-ttl: %q is not a duration such as 5m", v.Get("storage-cache-ttl")))
	}
	a.storage.cacheTTL = cacheTTL
	a.storage.s3.pathStyle = boolean("storage-s3-path-style")
	a.storage.s3.endpoint = str("storage-s3-endpoint")
	a.storage.s3.publicEndpoint = str("storage-s3-public-endpoint")
	signedTTL, err := cast.ToDurationE(v.Get("storage-signed-url-ttl"))
	if err != nil {
		errs = append(errs, fmt.Errorf("storage-signed-url-ttl: %q is not a duration such as 5m", v.Get("storage-signed-url-ttl")))
	}
	a.storage.signedTTL = signedTTL
	a.storage.s3.region = str("storage-s3-region")

	a.ui.disabled = boolean("disable-ui")
	a.ui.enable = true
	if v.InConfig("ui.enable") {
		a.ui.enable = boolean("ui.enable")
		a.ui.enableSet = true
	}
	a.ui.host = a.addr
	if v.InConfig("ui.host") {
		a.ui.host = str("ui.host")
	}
	a.ui.port = defaultUIPort
	if v.InConfig("ui.port") {
		a.ui.port = int(i64("ui.port"))
	}
	a.ui.basePath = str("ui.base-path")
	a.ui.publicURL = str("ui.public-url")
	a.ui.apiURL = str("ui.api-url")
	if v.InConfig("cors.allowed-origins") {
		origins, err := cast.ToStringSliceE(v.Get("cors.allowed-origins"))
		if err != nil {
			errs = append(errs, fmt.Errorf("cors.allowed-origins: %v", err))
		}
		// An empty list is kept as such: no origin at all, not the default.
		a.corsOrigins = append([]string{}, origins...)
	}

	if len(errs) > 0 {
		return a, usageError{errors.Join(errs...)}
	}
	return a, validate(&a)
}

// expandPath replaces $VAR and ${VAR} by their value, and a leading ~ by the home directory.
// An unset variable is an error, not an empty string: "$HOMEE/x" must not become "/x".
func expandPath(p string) (string, error) {
	var missing []string
	p = os.Expand(p, func(name string) string {
		v, ok := os.LookupEnv(name)
		if !ok {
			missing = append(missing, "$"+name)
		}
		return v
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("environment variable %s is not set", strings.Join(missing, ", "))
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot expand ~: %v", err)
		}
		p = home + p[1:]
	} else if strings.HasPrefix(p, "~") {
		return "", fmt.Errorf("%s: only ~ and ~/ are expanded, not ~user", p)
	}
	return p, nil
}

// validate checks the settings and completes the derived ones (absolute paths, audit log).
// --asset-path is required: defaulting to the working directory would publish whatever it holds.
func validate(a *arguments) error {
	if a.absAsset == "" {
		return usagef("asset-path is required (--asset-path, %s or asset-path in the config file)", envName("asset-path"))
	}
	abs, err := filepath.Abs(a.absAsset)
	if err != nil {
		return usagef("asset-path: %v", err)
	}
	// Whatever the storage, the asset path holds the uploads being received (.uploads-tmp)
	// and the default audit log.
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return usagef("asset-path %s is not an existing directory", abs)
	}
	a.absAsset = abs

	if a.port < 0 || a.port > 65535 {
		return usagef("port %d is out of range 0-65535", a.port)
	}
	if (a.tlsCert == "") != (a.tlsKey == "") {
		return usagef("tls-cert and tls-key go together")
	}
	for _, l := range []struct {
		name string
		v    int64
	}{{"max-version-mb", a.maxVersionMB}, {"max-version-files", int64(a.maxVersionFiles)}, {"max-staging-mb", a.maxStagingMB}, {"min-free-mb", a.minFreeMB}} {
		if l.v < 0 {
			return usagef("%s cannot be negative", l.name)
		}
	}
	if a.stagingTTL != 0 && a.stagingTTL < minStagingTTL {
		return usagef("staging-ttl must be 0 or at least %s", minStagingTTL)
	}
	for _, l := range []struct {
		name string
		v    int64
	}{{"upload-part-mb", a.uploadPartMB}, {"max-chunked-upload-mb", a.maxChunkedUploadMB}, {"max-upload-sessions", int64(a.maxUploadSessions)}} {
		if l.v < 1 {
			return usagef("%s must be at least 1", l.name)
		}
	}
	if a.uploadSessionTTL != 0 && a.uploadSessionTTL < minStagingTTL {
		return usagef("upload-session-ttl must be 0 or at least %s: a part may take 30 min", minStagingTTL)
	}

	if a.publicURL != "" {
		u, err := url.Parse(a.publicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(a.publicURL, "?") {
			return usagef("public-url %q must be an http or https URL with no user, query or fragment, such as https://registry.example.com", a.publicURL)
		}
		a.publicURL = strings.TrimRight(a.publicURL, "/")
	}

	if err := validateUI(a); err != nil {
		return err
	}

	if a.auditLog == "" {
		a.auditLog = filepath.Join(a.absAsset, "bin.local", "audit.log")
	}
	if a.auditLog, err = filepath.Abs(a.auditLog); err != nil {
		return usagef("audit-log: %v", err)
	}
	// The file routes serve some trees under the asset path: the audit log must not be in one.
	if rel, err := filepath.Rel(a.absAsset, a.auditLog); err == nil && localregistry.IsPublicFile(filepath.ToSlash(rel)) {
		return usagef("audit-log %s would be downloadable: put it outside bin.local/assets and assets", a.auditLog)
	}
	if err := validateStorage(&a.storage); err != nil {
		return err
	}
	return validateAuth(a)
}

// validateStorage checks storage-type and storage-staging, and fills their defaults.
func validateStorage(s *storageArguments) error {
	availableStorageType := []string{
		"disk",
		"s3",
	}
	if s.stype == "" {
		s.stype = "disk"
	}
	if err := resolveStaging(s); err != nil {
		return err
	}
	if !slices.Contains(availableStorageType, s.stype) {
		return usagef("storage-type %q is not supported yet: use disk or s3", s.stype)
	}
	if s.cacheTTL < 0 {
		return usagef("storage-cache-ttl cannot be negative")
	}
	switch s.downloads {
	case "", "proxy":
		s.downloads = "proxy"
	case "redirect":
		if s.stype == "disk" {
			return usagef("storage-downloads=redirect needs storage-type s3: the disk cannot sign URLs")
		}
		if s.signedTTL < localregistry.MinSignedURLTTL || s.signedTTL > localregistry.MaxSignedURLTTL {
			return usagef("storage-signed-url-ttl must be between 1m and 168h, not %s", s.signedTTL)
		}
	default:
		return usagef("storage-downloads must be proxy or redirect, not %q", s.downloads)
	}
	if s.stype != "s3" {
		// Without storage-type s3 these settings would be ignored: versions would land on the
		// disk while the bucket is believed to hold them.
		if s.bucket != "" || s.prefix != "" || s.s3.region != "" || s.s3.endpoint != "" || s.s3.publicEndpoint != "" || s.s3.pathStyle {
			return usagef("storage-bucket, storage-prefix and storage-s3-* need storage-type s3")
		}
		return nil
	}
	if s.bucket == "" {
		return usagef("storage-type s3 needs storage-bucket")
	}
	for key, endpoint := range map[string]string{"storage-s3-endpoint": s.s3.endpoint, "storage-s3-public-endpoint": s.s3.publicEndpoint} {
		if endpoint == "" {
			continue
		}
		u, err := url.Parse(endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return usagef("%s %q must be an http or https URL, such as http://minio:9000", key, endpoint)
		}
	}
	return nil
}

// resolveStaging checks storage-staging against storage-type and fills its default: local for
// the disk, remote for an object storage. An object storage takes both; the disk only local,
// since a remote staging is the store itself.
func resolveStaging(s *storageArguments) error {
	switch s.staging {
	case "":
		s.staging = "local"
		if s.stype != "disk" {
			s.staging = "remote"
		}
	case "local":
	case "remote":
		if s.stype == "disk" {
			return usagef("storage-staging=remote needs an object storage: with storage-type disk, use local")
		}
	default:
		return usagef("storage-staging must be local or remote, not %q", s.staging)
	}
	return nil
}

// source tells where the effective value of key comes from.
func source(v *viper.Viper, fs *pflag.FlagSet, key string) string {
	if f := fs.Lookup(key); f != nil && f.Changed {
		return "flag"
	}
	if _, ok := os.LookupEnv(envName(key)); ok {
		return "env " + envName(key)
	}
	if v.InConfig(key) {
		return "config file"
	}
	return "default"
}
