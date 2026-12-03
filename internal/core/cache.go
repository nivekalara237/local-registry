package core

import (
	"context"
	"errors"
	"path"
	"sync"
	"time"

	"github.com/nivekalara237/local-registry/internal/storage"
)

// DefaultCacheTTL bounds how long a ReadCache keeps an answer: changes made to an object store
// by hand (a restore, a removed version) show after at most this long.
const DefaultCacheTTL = 5 * time.Minute

// ReadCache keeps in memory what the read routes derive from an object store (the product
// list, each index), where every List and Get costs latency and money. The server empties it
// at each publication; entries also expire after their ttl. A nil ReadCache, or a ttl of 0,
// keeps nothing. It assumes a single server writes the store, as the registry already does.
type ReadCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	gen     uint64 // bumped by Invalidate: a value loaded across it is not kept
	entries map[string]cacheEntry
}

type cacheEntry struct {
	value   any
	expires time.Time
}

// NewReadCache returns a cache keeping answers for ttl.
func NewReadCache(ttl time.Duration) *ReadCache {
	return &ReadCache{ttl: ttl, entries: map[string]cacheEntry{}}
}

// Get returns the answer cached for key, or loads it. Errors are not kept, ErrNotFound
// included: requests for random names cannot fill the cache.
func (c *ReadCache) Get(key string, load func() (any, error)) (any, error) {
	if c == nil || c.ttl <= 0 {
		return load()
	}
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && time.Now().Before(e.expires) {
		c.mu.Unlock()
		return e.value, nil
	}
	gen := c.gen
	c.mu.Unlock()

	v, err := load()
	if err == nil {
		c.mu.Lock()
		if c.gen == gen {
			c.entries[key] = cacheEntry{value: v, expires: time.Now().Add(c.ttl)}
		}
		c.mu.Unlock()
	}
	return v, err
}

// Invalidate forgets every answer, including those being loaded.
func (c *ReadCache) Invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	clear(c.entries)
}

// StagingUsage tracks the files staged in an object store, so the quotas need not list the
// whole staging at each upload. It is loaded with one Walk at first use, then kept up to date
// by Set and Remove; Reset makes the next use walk again. A nil StagingUsage tracks nothing.
type StagingUsage struct {
	mu       sync.Mutex
	loaded   bool
	gen      uint64                      // bumped by every change: a Walk across it is not kept
	versions map[string]map[string]int64 // staging key of a version → file name → size
	total    int64
}

// Usage returns the bytes and files staged under the version prefix staging, the size of its
// file name (-1 when absent), and the bytes staged for all versions under uploads, in b.
func (u *StagingUsage) Usage(ctx context.Context, b storage.AbstractBackend, uploads, staging, name string) (versionBytes int64, versionFiles int, existing, allBytes int64, err error) {
	u.mu.Lock()
	if !u.loaded {
		gen := u.gen
		u.mu.Unlock()
		versions, total, err := walkStaging(ctx, b, uploads)
		if err != nil {
			return 0, 0, 0, 0, err
		}
		u.mu.Lock()
		if u.gen == gen {
			u.versions, u.total, u.loaded = versions, total, true
		} else {
			// Changed while walking: answer from this walk, keep nothing.
			defer u.mu.Unlock()
			return summarize(versions, total, staging, name)
		}
	}
	defer u.mu.Unlock()
	return summarize(u.versions, u.total, staging, name)
}

func summarize(versions map[string]map[string]int64, total int64, staging, name string) (int64, int, int64, int64, error) {
	files := versions[staging]
	var bytes int64
	for _, size := range files {
		bytes += size
	}
	existing, ok := files[name]
	if !ok {
		existing = -1
	}
	return bytes, len(files), existing, total, nil
}

// walkStaging lists every staged file under uploads, by version.
func walkStaging(ctx context.Context, b storage.AbstractBackend, uploads string) (map[string]map[string]int64, int64, error) {
	versions := map[string]map[string]int64{}
	var total int64
	err := b.Walk(ctx, uploads, func(key string, e storage.Entry) error {
		dir := path.Dir(key)
		if versions[dir] == nil {
			versions[dir] = map[string]int64{}
		}
		versions[dir][e.Name] = e.Size
		total += e.Size
		return nil
	})
	if errors.Is(err, storage.ErrNotExist) {
		err = nil
	}
	return versions, total, err
}

// Set records that the file name of the version at staging now holds size bytes.
func (u *StagingUsage) Set(staging, name string, size int64) {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.gen++
	if !u.loaded {
		return
	}
	if u.versions[staging] == nil {
		u.versions[staging] = map[string]int64{}
	}
	u.total += size - u.versions[staging][name]
	u.versions[staging][name] = size
}

// Remove records that the file name of the version at staging is gone.
func (u *StagingUsage) Remove(staging, name string) {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.gen++
	if !u.loaded {
		return
	}
	u.total -= u.versions[staging][name]
	delete(u.versions[staging], name)
	if len(u.versions[staging]) == 0 {
		delete(u.versions, staging)
	}
}

// Reset forgets the tracked files: the next Usage walks the staging again.
func (u *StagingUsage) Reset() {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.gen++
	u.loaded, u.versions, u.total = false, nil, 0
}
