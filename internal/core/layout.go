package core

import (
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/nivekalara237/local-registry/internal/storage"
)

var nameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
var pathRe = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*/?$`)

// ValidName reports whether s is a single path segment that stays inside its parent directory.
func ValidName(s string) bool {
	return nameRe.MatchString(s) && s != "." && s != ".."
}

// ValidPath reports whether s is a safe relative path.
func ValidPath(s string) bool {
	if !pathRe.MatchString(s) {
		return false
	}
	for segment := range strings.SplitSeq(strings.TrimSuffix(s, "/"), "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// publicDirs are the only trees, relative to the asset path, that file routes serve:
// published releases, and the legacy tree read by POST /releases/{version}.
// Staging (bin.local/.uploads*) and everything else under the asset path stay private.
var publicDirs = []string{"bin.local/assets/", "assets/"}

// IsPublicFile reports whether name, a slash-separated path relative to the asset path,
// may be served by a file route: a clean path inside one of the public trees with no
// segment starting with "." (no .., no hidden files such as .git or a .tmp-* in progress).
func IsPublicFile(name string) bool {
	if !fs.ValidPath(name) {
		return false
	}
	for seg := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(seg, ".") {
			return false
		}
	}
	for _, dir := range publicDirs {
		if strings.HasPrefix(name, dir) {
			return true
		}
	}
	return false
}

// Layout is the asset tree under the asset path, shared by every route that reads or writes it:
//
//	bin.local/assets/binaries/<product>/artifacts.json   latest release of <product>
//	bin.local/assets/binaries/<product>/<version>/       one release (binaries, checksums, artifacts.json, metadata.json)
//
// Path methods validate their names and return an error wrapping ErrNotFound for a name
// that is not a single safe segment.
type Layout struct {
	root           string
	store, staging storage.AbstractBackend
	cache          *ReadCache    // nil on a store with directories: the disk is read each time
	usage          *StagingUsage // nil on a staging with directories: the disk is walked each time
	signTTL        time.Duration // > 0: downloads redirect to URLs signed for that long
}

func NewLayout(assetPath string) Layout {
	d := storage.NewDisk(assetPath)
	return Layout{
		root:    assetPath,
		store:   d,
		staging: d,
	}
}

// NewLayoutWith is NewLayout with explicit backends: store holds the published versions,
// staging the uploads not yet published. assetPath still holds the local temp files.
// On an object store (no rename), reads are cached for DefaultCacheTTL (see WithReadCache) and
// the staged files are tracked in memory for the quotas.
func NewLayoutWith(assetPath string, store, staging storage.AbstractBackend) Layout {
	l := Layout{
		root:    assetPath,
		store:   store,
		staging: staging,
	}
	if !store.Caps().AtomicRename {
		l.cache = NewReadCache(DefaultCacheTTL)
	}
	if !staging.Caps().AtomicRename {
		l.usage = &StagingUsage{}
	}
	return l
}

// WithReadCache returns l with its reads of an object store cached for ttl (0: not cached).
// It has no effect on a store with directories, which is read at each request.
func (l Layout) WithReadCache(ttl time.Duration) Layout {
	if !l.store.Caps().AtomicRename {
		l.cache = NewReadCache(ttl)
	}
	return l
}

// WithSignedDownloads returns l with its downloads redirected (302) to URLs of the store signed
// for ttl, instead of streamed by the server. It has no effect on a store that cannot sign
// (the disk), whose files are still streamed.
func (l Layout) WithSignedDownloads(ttl time.Duration) Layout {
	if _, ok := l.store.(storage.Signer); ok && l.store.Caps().SignedURL {
		l.signTTL = ttl
	}
	return l
}

// SignedDownloadTTL is how long the URLs downloads redirect to are valid; 0: the server streams
// the files.
func (l Layout) SignedDownloadTTL() time.Duration {
	return l.signTTL
}

// Cache is the read cache of an object store, nil on the disk.
func (l Layout) Cache() *ReadCache {
	return l.cache
}

// StagingUsage tracks the files staged in an object store for the quotas, nil on the disk.
func (l Layout) StagingUsage() *StagingUsage {
	return l.usage
}

// Store is getter of backend of the published versions
func (l Layout) Store() storage.AbstractBackend {
	return l.store
}

// Staging is getter of backend of the uploaded files waiting for their publication
func (l Layout) Staging() storage.AbstractBackend {
	return l.staging
}

// Root is the asset path.
func (l Layout) Root() string {
	return l.root
}

// AssetsKey is the key of the tree walked by the catalogue (/artifacts/all).
func (l Layout) AssetsKey() string { return "bin.local/assets" }

// BinariesKey is the key under which every product lives.
func (l Layout) BinariesKey() string { return "bin.local/assets/binaries" }

// UploadsKey is the key of the staging area, outside AssetsKey.
func (l Layout) UploadsKey() string { return "bin.local/.uploads" }

// UploadPartsKey holds, in the staging backend, the uploads being sent to a staging without
// rename (an object store): each lands there under a random name, then is copied into its
// version. It is outside UploadsKey, so publishing, quotas and the staging purge never see it.
func (l Layout) UploadPartsKey() string { return "bin.local/.uploads-parts" }

// ProductKey is the key of <product>; an unsafe name gives an error wrapping ErrNotFound.
func (l Layout) ProductKey(product string) (string, error) {
	if !ValidName(product) {
		return "", fmt.Errorf("product %q: %w", product, ErrNotFound)
	}
	return path.Join(l.BinariesKey(), product), nil
}

// VersionKey is the key of the published <product>/<version>.
func (l Layout) VersionKey(product, version string) (string, error) {
	productDir, err := l.ProductKey(product)
	if err != nil {
		return "", err
	}
	if !ValidName(version) {
		return "", fmt.Errorf("version %q, %w", version, ErrNotFound)
	}
	return path.Join(productDir, version), nil
}

// ArtifactsKey is ArtifactsFile as a key.
func (l Layout) ArtifactsKey(product, version string) (string, error) {
	var dir string
	var err error
	if version == "" || version == "latest" {
		dir, err = l.ProductKey(product)
	} else {
		dir, err = l.VersionKey(product, version)
	}
	if err != nil {
		return "", err
	}
	return path.Join(dir, "artifacts.json"), nil
}

// StagingKey is StagingDir as a key, in the Staging backend.
func (l Layout) StagingKey(product, version string) (string, error) {
	if !ValidName(product) || !ValidName(version) {
		return "", fmt.Errorf("staging %q/%q: %w", product, version, ErrNotFound)
	}
	return path.Join(l.UploadsKey(), product, version), nil
}

// LegacyVersionKey is where versions lived before bin.local: assets/binaries/<product>/<version>.
// Its names are not validated: callers check them first.
func (l Layout) LegacyVersionKey(product, version string) string {
	return path.Join("assets", "binaries", product, version)
}

// abs is the local path of key under the asset path.
func (l Layout) abs(key string) string {
	return filepath.Join(l.root, filepath.FromSlash(key))
}

// AssetsDir is the tree walked by the catalogue (/artifacts/all).
func (l Layout) AssetsDir() string { return l.abs(l.AssetsKey()) }

// BinariesDir is BinariesKey as a local path.
func (l Layout) BinariesDir() string {
	return l.abs(l.BinariesKey())
}

// ProductDir is ProductKey as a local path.
func (l Layout) ProductDir(product string) (string, error) {
	k, err := l.ProductKey(product)
	if err != nil {
		return "", err
	}
	return l.abs(k), nil
}

// VersionDir is VersionKey as a local path.
func (l Layout) VersionDir(product, version string) (string, error) {
	k, err := l.VersionKey(product, version)
	if err != nil {
		return "", err
	}
	return l.abs(k), nil
}

// ArtifactsFile is <product>/artifacts.json for version "" or "latest", else <product>/<version>/artifacts.json.
func (l Layout) ArtifactsFile(product, version string) (string, error) {
	k, err := l.ArtifactsKey(product, version)
	if err != nil {
		return "", err
	}
	return l.abs(k), nil
}

// StagingDir holds the files PUT for a version until it is published. It lives in
// bin.local/.uploads, outside AssetsDir, so the catalogue never sees half an upload.
func (l Layout) StagingDir(product, version string) (string, error) {
	k, err := l.StagingKey(product, version)
	if err != nil {
		return "", err
	}
	return l.abs(k), nil
}

// UploadsDir holds every StagingDir; its total size is what UploadConfig.MaxStagingSize caps.
func (l Layout) UploadsDir() string {
	return l.abs(l.UploadsKey())
}

// UploadSessionsDir holds one directory per upload session (a large file sent in parts): its
// description, the file being assembled and a marker per part received. It is inside
// UploadTmpDir, on the same filesystem as the staging, so a completed file is renamed into it.
func (l Layout) UploadSessionsDir() string {
	return filepath.Join(l.UploadTmpDir(), "sessions")
}

// UploadTmpDir receives request bodies while they stream in, before they move to a StagingDir.
// It sits on the same filesystem as the staging and published trees, so moves are renames.
func (l Layout) UploadTmpDir() string {
	return filepath.Join(l.root, "bin.local", ".uploads-tmp")
}
