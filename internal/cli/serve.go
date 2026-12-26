package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	localregistry "github.com/nivekalara237/local-registry"
	"github.com/nivekalara237/local-registry/internal/auth"
	"github.com/nivekalara237/local-registry/internal/webapp"
)

func newServeCmd(serve serveFunc) *cobra.Command {
	v := viper.New()
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the registry server",
		Long: `Run the registry server until SIGINT or SIGTERM, then drain in-flight requests for up to 10 s.

Exit status: 0 after a clean stop, 1 if the server fails (port in use, bad TLS
certificate, unreadable audit log), 2 for a usage or configuration error.
` + configHelp,
		Example: `  # Read-only, local
  local-registry serve --asset-path /srv/registry

  # Network, HTTPS, upload enabled
  LOCAL_REGISTRY_UPLOAD_TOKEN=change-me local-registry serve --asset-path /srv/registry \
    --address 0.0.0.0 --tls-cert fullchain.pem --tls-key privkey.pem

  # Everything from a configuration file
  local-registry serve --config /etc/local-registry/config.yaml`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := loadConfig(v, cmd.Flags(), cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			if err := generateToken(&a, cmd.OutOrStdout(), cmd.ErrOrStderr()); err != nil {
				return err
			}
			return serve(a, cmd.ErrOrStderr())
		},
	}
	addFlags(cmd.Flags())
	return cmd
}

// generatedTokenBytes is the entropy of a generated token: 32 bytes, 64 hex digits.
const generatedTokenBytes = 32

// generateToken applies --disable-generate-token=false. With no token configured, it draws a
// random one and prints it on stdout only: never through the logs or the audit log, which may
// end up in files. With a token configured, that token stays in use and a warning says so.
func generateToken(a *arguments, stdout, stderr io.Writer) error {
	if !a.generateToken {
		return nil
	}
	if a.uploadToken != "" {
		log.New(stderr, "", log.LstdFlags).Printf(
			"WARN upload token generation skipped: a token is already configured (%s) and stays in use; "+
				"unset %s and upload-token to get a generated one, or drop --disable-generate-token=false",
			a.tokenSource, envName(tokenKey))
		return nil
	}
	b := make([]byte, generatedTokenBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Errorf("generating the upload token: %w", err)
	}
	a.uploadToken = hex.EncodeToString(b)
	fmt.Fprintf(stdout, "Upload token: %s\n", a.uploadToken)
	fmt.Fprintf(stdout, "  generated for this run only and saved nowhere: it changes at each start (token_id %s)\n",
		localregistry.TokenID(a.uploadToken))
	return nil
}

// serveRegistry runs the server until SIGINT or SIGTERM.
func serveRegistry(a arguments, stderr io.Writer) error {
	args = a
	if args.debug {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}
	if args.uploadToken == "" && !hasUsers(args) {
		fmt.Fprintf(stderr, "%s is not set: upload is disabled\n", envName(tokenKey))
	}
	server, err := newServer()
	if err != nil {
		return err
	}
	if (args.uploadToken != "" || hasUsers(args)) && !server.TLSEnabled() && !isLoopback(args.addr) {
		fmt.Fprintf(stderr, "warning: upload is enabled on %s without TLS: the token or the passwords travel in clear text (use --tls-cert/--tls-key or a TLS reverse proxy)\n", args.addr)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return server.ServeContext(ctx)
}

func isLoopback(addr string) bool {
	if addr == "localhost" {
		return true
	}
	ip := net.ParseIP(addr)
	return ip != nil && ip.IsLoopback()
}

func newServer() (*localregistry.LocalRegistryServer, error) {
	l, err := newLayout(args.storage, args.absAsset)
	if err != nil {
		return nil, err
	}
	logStorage(args.storage, args.minFreeMB)
	server := localregistry.NewLocalRegistryServerWith(args.port, args.addr, l)
	if args.tlsCert != "" {
		if err := server.SetTLS(args.tlsCert, args.tlsKey); err != nil {
			return nil, err
		}
	}
	if args.auditLog != "" {
		a, err := localregistry.OpenAuditLog(args.auditLog)
		if err != nil {
			return nil, err
		}
		server.SetAuditLog(a)
	}
	server.AddUploadRoutes(localregistry.UploadConfig{
		Token:              args.uploadToken,
		Auth:               &args.auth,
		MaxFileSize:        args.maxUploadMB << 20,
		MaxVersionSize:     limit(args.maxVersionMB << 20),
		MaxVersionFiles:    limit(args.maxVersionFiles),
		MaxStagingSize:     limit(args.maxStagingMB << 20),
		MinFreeSpace:       limit(args.minFreeMB << 20),
		StagingTTL:         limit(args.stagingTTL),
		PartSize:           args.uploadPartMB << 20,
		MaxChunkedFileSize: args.maxChunkedUploadMB << 20,
		MaxOpenSessions:    args.maxUploadSessions,
		SessionTTL:         args.uploadSessionTTL, // 0: as StagingTTL
		PublicURL:          args.publicURL,
		UIURL:              uiAddress(),
		ProtectReads:       args.protectReads,
	})
	if args.protectReads {
		slog.Info("reads need credentials (anonymous-read=false)", "public", localregistry.PublicPaths)
	}
	if args.auth.Session.Enable {
		session := args.auth.Session.WithDefaults()
		slog.Info("login sessions on: browsers may read with a cookie, kept in memory (a restart logs everybody out)",
			"idle-timeout", session.IdleTimeout, "absolute-timeout", session.AbsoluteTimeout, "max-per-user", session.MaxPerUser)
	}
	if (args.auth.Type == auth.AuthMethodOAuth2 || args.auth.Type == auth.AuthMethodOIDC) && args.auth.OAuth2 != nil {
		for _, issuer := range args.auth.OAuth2.WithDefaults().Issuers {
			slog.Info("oauth2 issuer trusted", "name", issuer.Name, "issuer", issuer.Issuer,
				"audience", issuer.Audience, "keys", issuer.KeySource(), "algorithms", issuer.Algorithms)
		}
	}

	// curl --request GET localhost:8077/assets/binary/vcs-gitlab-latest -o  bitlab.bin
	server.AddFileRoute("/assets/binary/{filePath}", "GET", "filePath")
	server.AddFileRoute("/assets/checksum/{filename}", "GET", "filename")
	server.AddReleaseRoutes(args.publicURL)
	server.AddProductRoutes()
	server.AddProductSchema()
	// Liveness probe (Docker HEALTH CHECK, load balancers): answers as soon as the server serves.
	server.AddRoute("/healthz", "GET", func(ctx context.Context, s ...string) any { return map[string]string{"status": "ok"} })
	// Same answer, under the name Kubernetes uses for a liveness probe.
	server.AddRoute("/livez", "GET", func(ctx context.Context, s ...string) any { return map[string]string{"status": "ok"} })
	server.AddRouteE("/{product}/artifacts", "GET", fnGetArtifacts(l))
	server.AddRouteE("/{product}/artifacts/{version}", "GET", fnGetArtifacts(l))
	server.AddRouteE("/artifacts/all", "GET", fnGetAllArtifacts(l))

	server.SetCORS(args.corsOrigins)
	if err := addWebApp(server); err != nil {
		return nil, err
	}
	return server, nil
}

// uiAddress is the address of the web interface, where a redirect login brings the browser back:
// ui.public-url (set, or derived when the interface is served) followed by ui.base-path; "" when
// unknown.
func uiAddress() string {
	if args.ui.publicURL == "" {
		return ""
	}
	return args.ui.publicURL + args.ui.basePath
}

// addWebApp starts the web interface next to the API when it is active, and says in the log
// which mode the server runs in, and why.
func addWebApp(server *localregistry.LocalRegistryServer) error {
	if !args.ui.active {
		slog.Info("web interface off: API only", "reason", args.ui.reason, "cors", args.corsOrigins)
		if args.ui.reason == uiNotBundled && args.ui.enable && args.ui.enableSet {
			slog.Warn("ui.enable is true but this binary holds no web interface: use the local-registry-ui build or the :<version>-ui image")
		}
		return nil
	}
	files := webAppFiles()
	h, err := webapp.Handler(files, webapp.Config{APIURL: args.ui.apiURL, BasePath: args.ui.basePath})
	if err != nil {
		return err
	}
	server.SetWebApp(h, args.ui.host, args.ui.port)
	slog.Info("web interface on", "url", args.ui.publicURL+args.ui.basePath+"/", "api", args.ui.apiURL, "cors", args.corsOrigins)
	if misplaced := webapp.MisplacedFiles(files, args.ui.basePath); len(misplaced) > 0 {
		// The page would load index.html in place of its scripts and styles: a blank page.
		slog.Warn("the web interface was built for another base path than ui.base-path: set ui.base-path to the VITE_BASE_PATH of its build",
			"ui.base-path", displayBasePath(args.ui.basePath), "not found", misplaced)
	}
	return nil
}

// storageCheckTimeout bounds the startup checks of a remote storage: an unreachable endpoint
// stops the server instead of blocking it.
const storageCheckTimeout = 30 * time.Second

// newLayout builds the store storage-type names, then the layout storage-staging gives it.
func newLayout(s storageArguments, absAsset string) (localregistry.Layout, error) {
	var store localregistry.Backend
	switch s.stype {
	case "disk":
		store = debugBackend(localregistry.NewDiskBackend(absAsset), "disk")
	case "s3":
		ctx, cancel := context.WithTimeout(context.Background(), storageCheckTimeout)
		defer cancel()
		b, err := localregistry.NewAmazonS3Backend(ctx, localregistry.S3Config{
			Bucket:         s.bucket,
			Prefix:         s.prefix,
			Region:         s.s3.region,
			Endpoint:       s.s3.endpoint,
			PathStyle:      s.s3.pathStyle,
			CheckWrite:     args.uploadToken != "",
			PublicEndpoint: s.s3.publicEndpoint,
		})
		if err != nil {
			return localregistry.Layout{}, fmt.Errorf("storage-type s3: %w", err)
		}
		store = debugBackend(b, "s3")
	default:
		return localregistry.Layout{}, usagef("storage-type %q is not supported yet: use disk or s3", s.stype)
	}
	return layoutFor(s, absAsset, store), nil
}

// layoutFor pairs store, which holds the published versions, with the staging backend, which
// holds the uploads waiting for their publication. A remote staging is store itself: the same
// bucket, so publishing copies server-side. A local staging is a disk backend on the asset path.
// On the disk, both are the same backend and publishing renames.
func layoutFor(s storageArguments, absAsset string, store localregistry.Backend) localregistry.Layout {
	staging := store
	if s.stype != "disk" && s.staging == "local" {
		staging = debugBackend(localregistry.NewDiskBackend(absAsset), "disk")
	}
	l := localregistry.NewLayoutWith(absAsset, store, staging).
		WithReadCache(s.cacheTTL)
	if s.downloads == "redirect" {
		l = l.WithSignedDownloads(s.signedTTL)
	}
	return l
}

// debugBackend is b with its operations written at the debug level under --debug, else b.
func debugBackend(b localregistry.Backend, name string) localregistry.Backend {
	if !args.debug {
		return b
	}
	return localregistry.NewDebugBackend(b, name)
}

// logStorage says where versions and uploads go; with a remote staging, min-free-mb only
// protects the local temp files of the uploads.
func logStorage(s storageArguments, minFreeMB int64) {
	slog.Info("storage", "type", s.stype, "staging", s.staging, "downloads", s.downloads)
	if s.staging == "remote" && minFreeMB > 0 {
		slog.Info("min-free-mb only covers bin.local/.uploads-tmp: the staging is remote")
	}
}

// fnGetAllArtifacts returns the /artifacts/all route on the asset tree of l.
func fnGetAllArtifacts(l localregistry.Layout) func(context context.Context, s ...string) (any, error) {
	return func(context context.Context, s ...string) (any, error) {
		return (&localregistry.Asset{}).FindAssetContentsIn(context, l.Store(), l.AssetsKey())
	}
}

// fnGetArtifacts returns the /{product}/artifacts[/{version}] route on the asset tree of l.
func fnGetArtifacts(l localregistry.Layout) func(context context.Context, s ...string) (any, error) {
	return func(context context.Context, pvs ...string) (any, error) {
		var version string
		var product string
		if len(pvs) > 0 {
			product = pvs[0]
		}
		if len(pvs) > 1 {
			version = pvs[1]
		}
		artifactsFile, err := l.ArtifactsKey(product, version)
		if err != nil {
			return nil, err
		}
		file, err := l.Store().Get(context, artifactsFile)
		if err != nil {
			return nil, err
		}
		var res any
		if err := json.Unmarshal(file, &res); err != nil {
			return nil, err
		}
		return res, nil
	}
}
