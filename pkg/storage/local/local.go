package local

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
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
	name, err := storage.Name(o.Kind, o.Scope, o.Rev)
	if err != nil {
		return err
	}
	data := storage.Frame(o)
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
	_, _, err = storage.ReadHead(f, size, o.Rev)
	return err
}

func (s local) FetchHead(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name, err := storage.Name(kind, scope, rev)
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
	head, _, err := storage.ReadHead(f, size, rev)
	return head, err
}

// OpenPayload streams the payload. The file stays open until the reader is
// closed, and reads only the payload's range.
func (s local) OpenPayload(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name, err := storage.Name(kind, scope, rev)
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
	_, offset, err := storage.ReadHead(f, size, rev)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	section, err := storage.PayloadSection(f, size, offset)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{section, f}, nil
}

func (s local) Discover(ctx context.Context, kind storage.Kind, scope string) ([]digest.Digest, error) {
	prefix, err := storage.NamePrefix(kind, scope)
	if err != nil {
		return nil, err
	}
	names, err := s.names(ctx)
	if err != nil {
		return nil, err
	}
	var revs []digest.Digest
	for _, name := range names {
		if rev, ok := storage.RevFromName(prefix, name); ok {
			revs, err = storage.AppendDiscoveryRef(revs, kind, rev)
			if err != nil {
				return nil, err
			}
		}
	}
	sort.Slice(revs, func(i, j int) bool { return strings.Compare(string(revs[i]), string(revs[j])) < 0 })
	return revs, ctx.Err()
}

// names lists the names of every revision stored here.
func (s local) names(ctx context.Context) ([]string, error) {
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
	var names []string
	var budget storage.ListingBudget
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := f.ReadDir(128)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		for _, entry := range entries {
			if err := budget.Add(entry.Name()); err != nil {
				return nil, err
			}
			names = append(names, entry.Name())
		}
		if errors.Is(err, io.EOF) {
			return names, nil
		}
	}
}

// DiscoverRequests lists the join requests newest first, up to MaxRequestRefs.
func (s local) DiscoverRequests(ctx context.Context) ([]storage.RequestRef, error) {
	names, err := s.names(ctx)
	if err != nil {
		return nil, err
	}
	var refs []storage.RequestRef
	for _, name := range names {
		if ref, ok := storage.RequestFromName(name); ok {
			refs = append(refs, ref)
		}
	}
	return storage.NewestRequests(refs), ctx.Err()
}

func (s local) Scopes(ctx context.Context) ([]string, error) {
	names, err := s.names(ctx)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return storage.BoundedScopes(names)
}

func (s local) Delete(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) error {
	name, err := storage.Name(kind, scope, rev)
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
