package storage

import (
	"context"
	"errors"
	"log/slog"
	"path"
	"slices"
	"sync"
	"time"

	"github.com/nivekalara237/local-registry/internal/progress"
)

// promoteConcurrency is how many files Promote copies at once.
const promoteConcurrency = 8

// Promote moves the files of a staged version from fromPrefix to toPrefix and writes commit last,
// with PutIfAbsent, so the version becomes visible in one step. It renames when from and to are
// the same Renamer, copies inside one backend, and streams from one backend to the other otherwise.
// The staged files are removed once commit is written; a failure before leaves them staged.
// Without a rename, an existing commit fails at once with ErrExists, and the leftovers of an
// interrupted Promote under toPrefix are removed first: they are not part of this version.
// The files but commit are copied promoteConcurrency at a time; commit is written only once
// they all are. known, when it has a file's Info (size, SHA-256), saves its Stat; nil is fine.
func Promote(ctx context.Context, from AbstractBackend, fromPrefix string, to AbstractBackend, toPrefix string, files []string, known map[string]Info, commit string) (err error) {
	if r, ok := from.(Renamer); ok && from == to {
		return r.Rename(ctx, fromPrefix, toPrefix)
	}
	mode := "stream"
	if from == to {
		mode = "copy"
	}
	start := time.Now()
	slog.DebugContext(ctx, "promote started", "mode", mode, "from", Name(from), "to", Name(to), "files", len(files), "dst", toPrefix)
	defer func() {
		attrs := []any{"mode", mode, "files", len(files), "dst", toPrefix, "duration", time.Since(start)}
		if err != nil {
			attrs = append(attrs, "error", err)
		}
		slog.DebugContext(ctx, "promote done", attrs...)
	}()
	hasCommit := slices.Contains(files, commit)
	if hasCommit {
		if ok, err := Exists(ctx, to, path.Join(toPrefix, commit)); err != nil {
			return err
		} else if ok {
			return ErrExists
		}
		if err := to.DeletePrefix(ctx, toPrefix); err != nil && !errors.Is(err, ErrNotExist) {
			return err
		}
	}
	if err := transferAll(ctx, from, fromPrefix, to, toPrefix, files, known, commit); err != nil {
		return err
	}
	if hasCommit {
		if err := transfer(ctx, from, path.Join(fromPrefix, commit), to, path.Join(toPrefix, commit), modeIfAbsent, knownInfo(known, commit)); err != nil {
			return err
		}
	}
	return from.DeletePrefix(ctx, fromPrefix)
}

// transferAll transfers every file but commit, promoteConcurrency at a time, and returns the
// first error; the transfers still running are then canceled.
func transferAll(ctx context.Context, from AbstractBackend, fromPrefix string, to AbstractBackend, toPrefix string, files []string, known map[string]Info, commit string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg       sync.WaitGroup
		once     sync.Once
		firstErr error
		slots    = make(chan struct{}, promoteConcurrency)
	)
	for _, f := range files {
		if f == commit {
			continue
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			err := transfer(ctx, from, path.Join(fromPrefix, f), to, path.Join(toPrefix, f), modePut, knownInfo(known, f))
			if err != nil {
				once.Do(func() { firstErr = err; cancel() })
			}
		})
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}

// knownInfo is the Info of name in known, nil when unknown.
func knownInfo(known map[string]Info, name string) *Info {
	if info, ok := known[name]; ok {
		return &info
	}
	return nil
}

type putMode int

const (
	modePut putMode = iota
	modeIfAbsent
)

// transfer copies src of from to dst of to: a native Copy inside one backend, a stream otherwise.
// A known Info spares the Stat of src: CopySized when the backend has it, and the size and
// SHA-256 sent with the stream.
func transfer(ctx context.Context, from AbstractBackend, src string, to AbstractBackend, dst string, mode putMode, known *Info) error {
	if from == to && mode == modePut {
		if c, ok := from.(SizedCopier); ok && known != nil {
			return c.CopySized(ctx, src, dst, known.Size)
		}
		return from.Copy(ctx, src, dst)
	}
	o, err := from.Open(ctx, src)
	if err != nil {
		return err
	}
	defer o.Close()
	var info Info
	switch d, ok := o.(Described); {
	case known != nil:
		info = *known
	case ok:
		info = d.Info()
	default:
		if info, err = from.Stat(ctx, src); err != nil {
			return err
		}
	}
	opts := PutOptions{Sha256: info.Sha256}
	tr := progress.Start(ctx, "promote", Name(from), Name(to), dst, info.Size)
	r := progress.Reader(tr, o)
	if mode == modeIfAbsent {
		err = to.PutIfAbsent(ctx, dst, r, info.Size, opts)
	} else {
		err = to.Put(ctx, dst, r, info.Size, opts)
	}
	tr.Done(err)
	return err
}
