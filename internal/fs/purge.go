package fs

import (
	"context"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/nivekalara237/local-registry/internal/core"
	"github.com/nivekalara237/local-registry/internal/storage"
)

// newestModTime is the latest modification time of the direct entries of prefix in b; an empty
// prefix gives the zero time, so an empty staged version is always stale.
func newestModTime(ctx context.Context, b storage.AbstractBackend, prefix string) (time.Time, error) {
	entries, err := b.List(ctx, prefix)
	if err != nil {
		return time.Time{}, err
	}
	var newest time.Time
	for _, e := range entries {
		if e.ModTime.After(newest) {
			newest = e.ModTime
		}
	}
	return newest, nil
}

// PurgeStaleUploads removes the staged versions nobody touched for longer than ttl, and the
// temporary files an interrupted server left behind. Each removal is audited.
func PurgeStaleUploads(reg *core.Registry, ttl time.Duration, now time.Time) {
	reg.UploadMu.Lock()
	defer reg.UploadMu.Unlock()

	ctx := context.Background()
	l := reg.Layout
	staging := l.Staging()
	productDirs, _ := staging.List(ctx, l.UploadsKey())
	for _, product := range productDirs {
		if !product.IsDir {
			continue
		}
		productDir := path.Join(l.UploadsKey(), product.Name)
		versions, _ := staging.List(ctx, productDir)
		for _, version := range versions {
			if !version.IsDir {
				continue
			}
			dir := path.Join(productDir, version.Name)
			newest, err := newestModTime(ctx, staging, dir)
			if err != nil || now.Sub(newest) <= ttl {
				continue
			}
			bytes, files, _ := usage(ctx, staging, dir)
			if err := staging.DeletePrefix(ctx, dir); err != nil {
				slog.Error("staging purge failed", "dir", dir, "error", err)
				continue
			}
			reg.Audit.Record(nil, "staging_purged", map[string]any{
				"product": product.Name, "version": version.Name,
				"files": files, "bytes": bytes,
				"idle": now.Sub(newest).Round(time.Second).String(),
			})
		}
		if rest, err := staging.List(ctx, productDir); err == nil && len(rest) == 0 {
			_ = staging.DeletePrefix(ctx, productDir)
		}
	}

	tmps, _ := os.ReadDir(l.UploadTmpDir())
	removed := 0
	for _, e := range tmps {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || now.Sub(info.ModTime()) <= ttl {
			continue
		}
		if os.Remove(filepath.Join(l.UploadTmpDir(), e.Name())) == nil {
			removed++
		}
	}
	if removed > 0 {
		reg.Audit.Record(nil, "tmp_purged", map[string]any{"files": removed})
	}
}

// RunPurger purges at once, then every min(ttl/2, 1h), until ctx is done.
func RunPurger(ctx context.Context, reg *core.Registry, ttl time.Duration) {
	PurgeStaleUploads(reg, ttl, time.Now())
	t := time.NewTicker(min(ttl/2, time.Hour))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			PurgeStaleUploads(reg, ttl, now)
		}
	}
}
