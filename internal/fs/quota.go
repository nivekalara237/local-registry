package fs

import (
	"context"
	"errors"
	"net/http"
	"path"
	"time"

	"github.com/nivekalara237/local-registry/internal/core"
	"github.com/nivekalara237/local-registry/internal/storage"
)

// Defaults applied by the upload routes to the zero values of their configuration.
const (
	DefaultMaxVersionSize  int64 = 2 << 30  // 2 GiB staged per version
	DefaultMaxVersionFiles       = 100      // files staged per version
	DefaultMaxStagingSize  int64 = 10 << 30 // 10 GiB staged in total
	DefaultMinFreeSpace    int64 = 1 << 30  // 1 GiB left free on the disk
	DefaultStagingTTL            = 24 * time.Hour
)

// FreeSpace returns the bytes available to this process on the filesystem holding path,
// and false when the platform cannot tell. A variable so tests can simulate a full disk.
var FreeSpace = diskFree

// Limits are the staging quotas, in bytes but MaxVersionFiles. A value of 0 or less disables
// a limit, except MaxFileSize, which always applies.
type Limits struct {
	MaxFileSize     int64 // one file
	MaxVersionSize  int64 // the files staged for one version (413 beyond)
	MaxVersionFiles int   // files staged for one version (422 beyond)
	MaxStagingSize  int64 // the files staged for all versions (507 beyond)
}

// usage returns the total size and count of the files under prefix in b; a missing prefix is empty.
func usage(ctx context.Context, b storage.AbstractBackend, prefix string) (bytes int64, files int, err error) {
	err = b.Walk(ctx, prefix, func(_ string, e storage.Entry) error {
		bytes += e.Size
		files++
		return nil
	})
	if errors.Is(err, storage.ErrNotExist) {
		return 0, 0, nil
	}
	return bytes, files, err
}

// stagedUsage returns the bytes and files staged for the version at staging, the size of its
// file name (-1 when absent), and the bytes staged for all versions. On an object store they
// come from the in-memory core.StagingUsage, loaded once; on disk, the staging is walked.
func stagedUsage(ctx context.Context, l core.Layout, staging, name string) (versionBytes int64, versionFiles int, existing, allBytes int64, err error) {
	st := l.Staging()
	if u := l.StagingUsage(); u != nil {
		return u.Usage(ctx, st, l.UploadsKey(), staging, name)
	}
	if versionBytes, versionFiles, err = usage(ctx, st, staging); err != nil {
		return 0, 0, 0, 0, err
	}
	if allBytes, _, err = usage(ctx, st, l.UploadsKey()); err != nil {
		return 0, 0, 0, 0, err
	}
	existing = -1
	if info, err := st.Stat(ctx, path.Join(staging, name)); err == nil {
		existing = info.Size
	}
	return versionBytes, versionFiles, existing, allBytes, nil
}

// Budget is how many bytes the next file of a version may hold, and the error to answer beyond it.
type Budget struct {
	Limit    int64
	TooLarge error
}

// UploadBudget applies the per-file, per-version and total staging quotas to the next file
// named name in staging. A file replacing one of the same name does not count twice.
func UploadBudget(ctx context.Context, cfg Limits, l core.Layout, product, version, staging, name string) (Budget, error) {
	versionBytes, versionFiles, existing, allBytes, err := stagedUsage(ctx, l, staging, name)
	if err != nil {
		return Budget{}, err
	}
	replacing := existing >= 0
	existing = max(existing, 0)

	if !replacing && cfg.MaxVersionFiles > 0 && versionFiles >= cfg.MaxVersionFiles {
		return Budget{}, core.Errorf(http.StatusUnprocessableEntity,
			"version %s/%s already has %d staged files (limit %d)", product, version, versionFiles, cfg.MaxVersionFiles)
	}

	b := Budget{Limit: cfg.MaxFileSize, TooLarge: core.Errorf(http.StatusRequestEntityTooLarge, "file exceeds %d bytes", cfg.MaxFileSize)}
	if cfg.MaxVersionSize > 0 {
		if rest := cfg.MaxVersionSize - (versionBytes - existing); rest < b.Limit {
			b = Budget{rest, core.Errorf(http.StatusRequestEntityTooLarge,
				"version %s/%s would exceed its staging quota of %d bytes", product, version, cfg.MaxVersionSize)}
		}
	}
	if cfg.MaxStagingSize > 0 {
		if rest := cfg.MaxStagingSize - (allBytes - existing); rest < b.Limit {
			b = Budget{rest, core.Errorf(http.StatusInsufficientStorage,
				"upload staging area is full (limit %d bytes): publish or abandon pending versions", cfg.MaxStagingSize)}
		}
	}
	b.Limit = max(b.Limit, 0)
	return b, nil
}

// CheckFreeSpace refuses (507) an upload of need bytes that would leave less than minFree free.
// A negative minFree disables the check.
func CheckFreeSpace(minFree int64, dir string, need int64) error {
	if minFree < 0 {
		return nil
	}
	free, ok := FreeSpace(dir)
	if ok && free-need < minFree {
		return core.Errorf(http.StatusInsufficientStorage, "not enough free disk space on the registry")
	}
	return nil
}
