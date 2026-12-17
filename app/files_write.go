package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/enbu-net/enbu/pkg/fsutil"
)

var errFileInTheWay = errors.New("a file enbu did not write is in the way")

func (a *App) folder() string {
	if a.RepositoryDir != "" {
		return a.RepositoryDir
	}
	return "."
}

// writeStaged streams to a private sibling and only installs a completely
// verified file. A caller can recheck the local base just before the rename.
func writeStaged(root *os.Root, name string, write func(*os.File) error, check func() error) error {
	return stageFile(root, name, write, check, root.Rename)
}

// writeNewStaged installs a verified file only at a new name. Linking the
// private sibling is an atomic no-replace operation; there is no fallback
// that can overwrite an existing file.
func writeNewStaged(root *os.Root, name string, write func(*os.File) error, check func() error) (string, error) {
	var cleanup string
	err := stageFile(root, name, write, check, func(src, dst string) error {
		var err error
		cleanup, err = publishNew(root, src, dst, root.Remove)
		return err
	})
	return cleanup, err
}

// Once Link succeeds the caller needs the path of the published plaintext
// copy, even if removal of the private staging name fails. Both names are
// already covered by ignoreOutput. Never retry installation on cleanup errors.
func publishNew(root *os.Root, src, dst string, remove func(string) error) (string, error) {
	if err := root.Link(src, dst); err != nil {
		return "", err
	}
	if err := remove(src); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return filepath.ToSlash(src), nil
	}
	return "", nil
}

func stageFile(root *os.Root, name string, write func(*os.File) error, check func() error, install func(string, string) error) error {
	native := filepath.FromSlash(name)
	var suffix [8]byte
	_, _ = rand.Read(suffix[:])
	tmp := filepath.FromSlash(path.Join(path.Dir(name), ".enbu-"+hex.EncodeToString(suffix[:])+".tmp"))
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	werr := write(f)
	if werr == nil {
		werr = fsutil.Sync(f)
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		// Check the destination once more just before the file appears: a
		// link or protected native alias put in since stays unused.
		werr = checkWritablePath(root, name)
	}
	if werr == nil && check != nil {
		werr = check()
	}
	if werr == nil {
		werr = install(tmp, native)
	}
	if werr != nil {
		_ = root.Remove(tmp)
		return werr
	}
	return nil
}

// checkNoLinks refuses a path whose folders are symbolic links: os.Root keeps
// a write inside the folder, and this keeps a shared path from reaching through
// a link elsewhere inside it, such as into .git. It checks before the write
// and again just before the rename. A local process that swaps a folder for
// a link in between can still redirect the write inside the folder.
func checkNoLinks(root *os.Root, name string) error {
	segments := strings.Split(name, "/")
	for i := 1; i < len(segments); i++ {
		info, err := root.Lstat(filepath.FromSlash(strings.Join(segments[:i], "/")))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errFileInTheWay
		}
	}
	return nil
}

func regularFile(root *os.Root, name string) bool {
	if checkWritablePath(root, name) != nil {
		return false
	}
	info, err := root.Lstat(filepath.FromSlash(name))
	return err == nil && info.Mode().IsRegular()
}
