package fsutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
)

// WriteFileAtomicRootWith replaces a single basename relative to an
// already-open directory capability. Unlike the path-string variant,
// neither temp creation, cleanup, nor rename can move into a replacement
// directory if its original path is renamed. The existing app continues
// to use WriteFileAtomicWith; this is a separate boundary.
func WriteFileAtomicRootWith(root *os.Root, name string, data []byte, perm os.FileMode, opts AtomicOptions) error {
	if root == nil || !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." || name == ".." {
		return os.ErrInvalid
	}
	opts.NoSync = opts.NoSync || skipSync.Load()
	tmp, f, err := atomicRootTemp(root)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tmp) }()
	if opts.Prepare != nil {
		err = opts.Prepare(f)
	}
	if err == nil {
		err = f.Chmod(perm)
	}
	if err == nil {
		if _, err = f.Write(data); err == nil && !opts.NoSync {
			err = f.Sync()
		}
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if opts.BeforeRename != nil {
		if err := opts.BeforeRename(); err != nil {
			return err
		}
	}
	c := clock.New()
	if err := retry(func() error { return root.Rename(tmp, name) }, transientRenameError, func(d time.Duration) { _ = clock.Wait(context.Background(), c, d) }); err != nil {
		return err
	}
	if !opts.NoSync {
		// Like fsutil.Rename, a failed/best-effort directory sync cannot
		// undo a completed rename. Windows may not support dir sync.
		if dir, err := root.Open("."); err == nil {
			_ = dir.Sync()
			_ = dir.Close()
		}
	}
	return nil
}
func atomicRootTemp(root *os.Root) (string, *os.File, error) {
	for range 8 {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return "", nil, err
		}
		name := TempPrefix + hex.EncodeToString(random[:])
		f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		return name, f, nil
	}
	return "", nil, os.ErrExist
}
