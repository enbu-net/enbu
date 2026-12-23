package local

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"uuid"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

type local struct{ dir string }

const revisionDir = "revisions"

// NewLocal stores each revision as one file under dir/revisions.
func New(dir string) storage.Store { return local{dir} }

func (s local) openRoot() (*os.Root, error) {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, err
	}
	return os.OpenRoot(s.dir)
}

func rejectSymlink(r *os.Root, name string) error {
	info, err := r.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("storage entry %s is not a regular file", name)
	}
	return nil
}

// syncSubdir syncs a directory below r, where renames into it were just made.
func syncSubdir(r *os.Root, dir string) error {
	sub, err := r.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = sub.Close() }()
	return syncDirectory(sub)
}

func readLocal(r *os.Root, path string) ([]byte, error) {
	if err := rejectSymlink(r, path); err != nil {
		return nil, err
	}
	f, err := r.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, storage.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, storage.MaxFrameBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > storage.MaxFrameBytes {
		return nil, storage.ErrTooLarge
	}
	return data, nil
}

// openLocal opens a stored object for ranged reads.
func openLocal(r *os.Root, path string) (*os.File, int64, error) {
	if err := rejectSymlink(r, path); err != nil {
		return nil, 0, err
	}
	f, err := r.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, storage.ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	if info.Size() > storage.MaxFrameBytes {
		_ = f.Close()
		return nil, 0, storage.ErrTooLarge
	}
	return f, info.Size(), nil
}

func (s local) Publish(ctx context.Context, o storage.Object) error {
	if err := storage.ValidateObject(o); err != nil {
		return err
	}
	name, err := storage.Name(o.Kind, o.Rev)
	if err != nil {
		return err
	}
	data := o.Head
	root, err := s.openRoot()
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.MkdirAll(revisionDir, 0o700); err != nil {
		return err
	}
	path := revisionDir + "/" + name
	if existing, err := readLocal(root, path); err == nil {
		if bytes.Equal(existing, data) {
			return nil
		}
		return fmt.Errorf("%w: %s already holds different content", storage.ErrCorrupt, name)
	} else if !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	pending := ".pending-" + uuid.NewV4().String()
	if err := root.WriteFile(pending, data, 0o600); err != nil {
		return err
	}
	defer func() { _ = root.Remove(pending) }()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := commitLocalFile(root, pending, path, func(r *os.Root) error { return syncSubdir(r, revisionDir) }); err != nil {
		return err
	}
	f, size, err := openLocal(root, path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if size != int64(len(data)) {
		return fmt.Errorf("%w: %s has the wrong size after publishing", storage.ErrCorrupt, name)
	}
	return o.Kind.VerifyHead(f, size, o.Rev)
}

func (s local) FetchHead(ctx context.Context, kind storage.Kind, rev digest.Digest) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name, err := storage.Name(kind, rev)
	if err != nil {
		return nil, err
	}
	root, err := s.openRoot()
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, size, err := openLocal(root, revisionDir+"/"+name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	head, err := kind.ReadHead(f, size, rev)
	return head, err
}

// Discover scans names in bounded batches without retaining foreign entries.
func (s local) Discover(ctx context.Context, kind storage.Kind) ([]digest.Digest, error) {
	prefix, err := storage.NamePrefix(kind)
	if err != nil {
		return nil, err
	}
	root, err := s.openRoot()
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(revisionDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var revs []digest.Digest
	var budget storage.ListingBudget
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		names, err := f.Readdirnames(128)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		for _, name := range names {
			if err := budget.Add(name); err != nil {
				return nil, err
			}
			if rev, ok := storage.RevFromName(prefix, name); ok {
				next, err := storage.AppendDiscoveryRef(revs, kind, rev)
				if err != nil {
					return nil, err
				}
				revs = next
			}
		}
		if errors.Is(err, io.EOF) {
			slices.Sort(revs)
			return revs, ctx.Err()
		}
	}
}

// DiscoverRequests lists the join requests newest first, up to MaxRequestRefs.
func (s local) Delete(ctx context.Context, kind storage.Kind, rev digest.Digest) error {
	name, err := storage.Name(kind, rev)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := s.openRoot()
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.Remove(revisionDir + "/" + name); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return storage.ErrNotFound
		}
		return err
	}
	return nil
}

func commitLocalFile(r *os.Root, pending, name string, syncDir func(*os.Root) error) error {
	if err := r.Rename(pending, name); err != nil {
		return err
	}
	if err := syncDir(r); err != nil {
		return fmt.Errorf("syncing storage directory after replacement (update is already visible): %w", err)
	}
	return nil
}
