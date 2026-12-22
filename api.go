package local_registry

import (
	"context"

	"github.com/nivekalara237/local-registry/internal/audit"
	"github.com/nivekalara237/local-registry/internal/core"
	"github.com/nivekalara237/local-registry/internal/endpoints"
	regfs "github.com/nivekalara237/local-registry/internal/fs"
	"github.com/nivekalara237/local-registry/internal/storage"
)

// The library's public API. The implementation lives in internal/, which other modules cannot
// import: these aliases keep every documented name reachable from this package.

type (
	// HTTPError is an error whose status and message are sent to the client as is.
	HTTPError = core.HTTPError
	// Layout is the asset tree under the asset path (see NewLayout).
	Layout = core.Layout
	// AuditLog is the audit log of the upload routes (see OpenAuditLog).
	AuditLog = audit.AuditLog
	// UploadConfig enables the upload routes (see AddUploadRoutes).
	UploadConfig = endpoints.UploadConfig
	// Release lists the files of one version, as POST /releases/{product}/{version} answers it.
	Release = endpoints.Release
	// ReleaseAsset is one file of a Release.
	ReleaseAsset = endpoints.ReleaseAsset
	// Asset scans the catalogue files (GET /artifacts/all).
	Asset         = endpoints.Asset
	AssetPath     = endpoints.AssetPath
	AssetContents = endpoints.AssetContents

	// ReleaseDocument is release.json, the description of a published version (local-registry/v1).
	ReleaseDocument  = endpoints.ReleaseDocument
	ReleaseArtifact  = endpoints.ReleaseArtifact
	ReleaseChecksums = endpoints.ReleaseChecksums
	Change           = endpoints.Change
	// ProductIndex is index.json, a product and its versions (local-registry/v1).
	ProductIndex   = endpoints.ProductIndex
	IndexVersion   = endpoints.IndexVersion
	ProductSummary = endpoints.ProductSummary
	// ProductFile is registry.yaml, the product card written by hand (local-registry/v1).
	ProductFile = endpoints.ProductFile
	Owner       = endpoints.Owner
	Link        = endpoints.Link

	// Backend is where a Layout stores the versions (see storage.AbstractBackend).
	Backend = storage.AbstractBackend
	// S3Config configures NewAmazonS3Backend: bucket, optional key prefix, region, and the
	// endpoint and path style of an S3-compatible store (MinIO…).
	S3Config = storage.S3Config
)

// ErrNotFound makes an AddRouteE handler answer 404.
var ErrNotFound = core.ErrNotFound

// PublicPaths answer without credentials even when UploadConfig.ProtectReads is set.
var PublicPaths = endpoints.PublicPaths

// APIVersion versions every document of the standard.
const APIVersion = endpoints.APIVersion

// Defaults applied to the zero values of UploadConfig.
const (
	DefaultMaxFileSize     = endpoints.DefaultMaxFileSize
	DefaultMaxVersionSize  = regfs.DefaultMaxVersionSize
	DefaultMaxVersionFiles = regfs.DefaultMaxVersionFiles
	DefaultMaxStagingSize  = regfs.DefaultMaxStagingSize
	DefaultMinFreeSpace    = regfs.DefaultMinFreeSpace
	DefaultStagingTTL      = regfs.DefaultStagingTTL
	// Defaults of the upload sessions, which send a large file in parts.
	DefaultPartSize           = endpoints.DefaultPartSize
	DefaultMaxChunkedFileSize = endpoints.DefaultMaxChunkedFileSize
	DefaultMaxOpenSessions    = endpoints.DefaultMaxOpenSessions
	// DefaultCacheTTL is how long reads of an object store are cached (see Layout.WithReadCache).
	DefaultCacheTTL = core.DefaultCacheTTL
	// MinSignedURLTTL and MaxSignedURLTTL bound the ttl of Layout.WithSignedDownloads.
	MinSignedURLTTL = storage.MinSignedURLTTL
	MaxSignedURLTTL = storage.MaxSignedURLTTL
)

// NewDiskBackend returns the backend that stores everything under root.
func NewDiskBackend(root string) Backend {
	return storage.NewDisk(root)
}

// NewAmazonS3Backend returns a backend on an S3 bucket (AWS S3 or a compatible store). It
// checks that the bucket is reachable, and with cfg.CheckWrite that it is writable; ctx bounds
// these checks. Credentials come from the default chain of the AWS SDK (AWS_* variables,
// profile, IAM role), never from cfg.
func NewAmazonS3Backend(ctx context.Context, cfg S3Config) (Backend, error) {
	store, err := storage.NewAmazonS3(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return store, nil
}

// NewDebugBackend returns b with each of its operations written at the debug level of slog, under
// name (disk, s3): the operation, its keys, the size, how long it took and its error.
func NewDebugBackend(b Backend, name string) Backend {
	return storage.Debug(b, name)
}

// NewLayoutWith is NewLayout with explicit backends: store holds the published versions,
// staging the uploads waiting for their publication. Local temp files stay under assetPath.
func NewLayoutWith(assetPath string, store, staging Backend) Layout {
	return core.NewLayoutWith(assetPath, store, staging)
}

// NewLayout returns the asset tree under assetPath.
func NewLayout(assetPath string) Layout { return core.NewLayout(assetPath) }

// ValidName reports whether s is a single path segment that stays inside its parent directory.
func ValidName(s string) bool { return core.ValidName(s) }

// IsPublicFile reports whether name, a slash-separated path relative to the asset path,
// may be served by a file route.
func IsPublicFile(name string) bool { return core.IsPublicFile(name) }

// OpenAuditLog opens path for appending, creating it (mode 0600) and its directory if needed.
func OpenAuditLog(path string) (*AuditLog, error) { return audit.OpenAuditLog(path) }

// TokenID identifies a token in the audit log without revealing it: the first 12 hex digits of its sha256.
func TokenID(token string) string { return audit.TokenID(token) }

// LatestVersion is the version that <product>/release.json of l designates.
func LatestVersion(l Layout, product string) (string, error) {
	return endpoints.LatestVersion(l, product)
}

// ListRelease lists the files of <product>/<version> ("latest" allowed) in l.
func ListRelease(ctx context.Context, l Layout, product, version, publicURL string) (*Release, error) {
	return endpoints.ListRelease(ctx, l, product, version, publicURL)
}

// ReadMetadata returns the metadata.json of the published version <product>/<version> in l, decoded.
func ReadMetadata(l Layout, product, version string) (any, error) {
	return endpoints.ReadMetadata(context.Background(), l, product, version)
}

// BuildIndex describes product from the disk: its versions that have a release.json, and its card.
func BuildIndex(ctx context.Context, l Layout, product string) (*ProductIndex, error) {
	return endpoints.BuildIndex(ctx, l, product)
}

// ReadIndex returns <product>/index.json while it matches the disk, else rebuilds the index.
func ReadIndex(ctx context.Context, l Layout, product string) (*ProductIndex, error) {
	return endpoints.ReadIndex(ctx, l, product)
}

// ListProducts summarises every product that has a version with a release.json.
func ListProducts(ctx context.Context, l Layout) ([]ProductSummary, error) {
	return endpoints.ListProducts(ctx, l)
}

// ReadReleaseDocument returns the release.json of <product>/<version> ("latest" allowed) as is.
func ReadReleaseDocument(ctx context.Context, l Layout, product, version string) ([]byte, error) {
	return endpoints.ReadReleaseDocument(ctx, l, product, version)
}
