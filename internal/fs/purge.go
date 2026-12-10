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

// releaseFile is the commit of a published version: a version exists only with it.
const releaseFile = "release.json"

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

// PurgeStaleUploads removes the staged versions nobody touched for longer than ttl, the upload
// sessions inactive for longer than sessionTTL (<= 0: never), and the temporary files and upload
// parts an interrupted server left behind. Each removal is audited.
func PurgeStaleUploads(reg *core.Registry, ttl, sessionTTL time.Duration, now time.Time) {
	reg.UploadMu.Lock()
	defer reg.UploadMu.Unlock()

	ctx := context.Background()
	l := reg.Layout
	staging := l.Staging()
	started := time.Now()
	slog.DebugContext(ctx, "purge started", "ttl", ttl)
	defer func() { slog.DebugContext(ctx, "purge done", "duration", time.Since(started)) }()
	// Removed versions change the staging, and orphans the products listed: forget both.
	defer l.Cache().Invalidate()
	defer l.StagingUsage().Reset()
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

	purgeOrphans(ctx, reg, ttl, now)
	purgeSessions(reg, sessionTTL, now)

	removed := 0
	// Parts of uploads an interrupted server did not copy into staging (object stores only).
	parts, _ := staging.List(ctx, l.UploadPartsKey())
	for _, p := range parts {
		if p.IsDir || now.Sub(p.ModTime) <= ttl {
			continue
		}
		if staging.Delete(ctx, path.Join(l.UploadPartsKey(), p.Name)) == nil {
			removed++
		}
	}

	tmps, _ := os.ReadDir(l.UploadTmpDir())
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

// purgeOrphans removes, from a store without directories, the version prefixes that have files
// but no release.json and that nobody touched for longer than ttl: the leftovers of a
// publication interrupted between the copy of the files and the commit. On a store with
// directories (the disk), a version without release.json may be one published before
// release.json existed: nothing is removed there.
func purgeOrphans(ctx context.Context, reg *core.Registry, ttl time.Duration, now time.Time) {
	l := reg.Layout
	store := l.Store()
	if store.Caps().AtomicRename {
		return
	}
	products, _ := store.List(ctx, l.BinariesKey())
	for _, product := range products {
		if !product.IsDir {
			continue
		}
		productDir := path.Join(l.BinariesKey(), product.Name)
		versions, _ := store.List(ctx, productDir)
		for _, version := range versions {
			if !version.IsDir {
				continue
			}
			dir := path.Join(productDir, version.Name)
			if ok, err := storage.Exists(ctx, store, path.Join(dir, releaseFile)); err != nil || ok {
				continue
			}
			newest, err := newestModTime(ctx, store, dir)
			if err != nil || now.Sub(newest) <= ttl {
				continue
			}
			bytes, files, _ := usage(ctx, store, dir)
			if err := store.DeletePrefix(ctx, dir); err != nil {
				slog.Error("orphan purge failed", "dir", dir, "error", err)
				continue
			}
			reg.Audit.Record(nil, "orphan_purged", map[string]any{
				"product": product.Name, "version": version.Name,
				"files": files, "bytes": bytes,
				"idle": now.Sub(newest).Round(time.Second).String(),
			})
		}
	}
}

// purgeSessions removes the upload sessions whose directory was not touched for longer than
// sessionTTL. A part being received touches its session when it starts and ends, and lasts at
// most the 30 min upload timeout, less than sessionTTL: an active session is never removed.
// It runs under UploadMu, as the rest of the purge.
func purgeSessions(reg *core.Registry, sessionTTL time.Duration, now time.Time) {
	if sessionTTL <= 0 {
		return
	}
	dir := reg.Layout.UploadSessionsDir()
	entries, _ := os.ReadDir(dir)
	removed := 0
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !e.IsDir() || now.Sub(info.ModTime()) <= sessionTTL {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			slog.Error("upload session purge failed", "upload_id", e.Name(), "error", err)
			continue
		}
		removed++
	}
	if removed > 0 {
		reg.Audit.Record(nil, "upload_session_purged", map[string]any{"sessions": removed})
	}
}

// RunPurger purges at once, then every half of the shortest positive ttl, at most every hour,
// until ctx is done.
func RunPurger(ctx context.Context, reg *core.Registry, ttl, sessionTTL time.Duration) {
	PurgeStaleUploads(reg, ttl, sessionTTL, time.Now())
	every := ttl
	if sessionTTL > 0 {
		every = min(every, sessionTTL)
	}
	t := time.NewTicker(min(every/2, time.Hour))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			PurgeStaleUploads(reg, ttl, sessionTTL, now)
		}
	}
}
