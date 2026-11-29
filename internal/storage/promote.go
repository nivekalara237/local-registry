package storage

import (
	"context"
	"errors"
	"path"
	"slices"
)

// Promote moves the files of a staged version from fromPrefix to toPrefix and writes commit last,
// with PutIfAbsent, so the version becomes visible in one step. It renames when from and to are
// the same Renamer, copies inside one backend, and streams from one backend to the other otherwise.
// The staged files are removed once commit is written; a failure before leaves them staged.
// Without a rename, an existing commit fails at once with ErrExists, and the leftovers of an
// interrupted Promote under toPrefix are removed first: they are not part of this version.
func Promote(ctx context.Context, from AbstractBackend, fromPrefix string, to AbstractBackend, toPrefix string, files []string, commit string) error {
	if r, ok := from.(Renamer); ok && from == to {
		return r.Rename(ctx, fromPrefix, toPrefix)
	}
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
	for _, f := range files {
		if f == commit {
			continue
		}
		if err := transfer(ctx, from, path.Join(fromPrefix, f), to, path.Join(toPrefix, f), modePut); err != nil {
			return err
		}
	}
	if hasCommit {
		if err := transfer(ctx, from, path.Join(fromPrefix, commit), to, path.Join(toPrefix, commit), modeIfAbsent); err != nil {
			return err
		}
	}
	return from.DeletePrefix(ctx, fromPrefix)
}

type putMode int

const (
	modePut putMode = iota
	modeIfAbsent
)

// transfer copies src of from to dst of to: a native Copy inside one backend, a stream otherwise.
func transfer(ctx context.Context, from AbstractBackend, src string, to AbstractBackend, dst string, mode putMode) error {
	if from == to && mode == modePut {
		return from.Copy(ctx, src, dst)
	}
	info, err := from.Stat(ctx, src)
	if err != nil {
		return err
	}
	o, err := from.Open(ctx, src)
	if err != nil {
		return err
	}
	defer o.Close()
	opts := PutOptions{Sha256: info.Sha256}
	if mode == modeIfAbsent {
		return to.PutIfAbsent(ctx, dst, o, info.Size, opts)
	}
	return to.Put(ctx, dst, o, info.Size, opts)
}
