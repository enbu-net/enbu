package app

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/enbu-net/enbu/pkg/fsutil"
	gitprovider "github.com/enbu-net/enbu/pkg/provider/git"
)

// ignoreOutput protects new files from an ordinary git add. It cannot
// untrack an indexed file or prevent git add -f. Use the destination's
// directory so a nested .gitignore cannot override the exclusion.
func ignoreOutput(ctx context.Context, root *os.Root, name string) error {
	dir := filepath.FromSlash(path.Dir(name))
	repo, err := gitprovider.NewClient().Inspect(ctx, filepath.Join(root.Name(), dir))
	if err != nil || !repo.HasGit {
		return err
	}
	scope, err := root.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer scope.Close()
	existing, mode, err := readIgnore(scope)
	if err != nil {
		return err
	}
	content := ignoreContent(existing, path.Base(name))
	if content == existing {
		return nil
	}
	return replaceIgnore(scope, existing, content, mode)
}

const gitIgnore = ".gitignore"

func readIgnore(dir *os.Root) (string, os.FileMode, error) {
	info, err := dir.Lstat(gitIgnore)
	if errors.Is(err, os.ErrNotExist) {
		return "", 0o644, nil
	}
	if err != nil {
		return "", 0, err
	}
	if !info.Mode().IsRegular() {
		return "", 0, errFileInTheWay
	}
	b, err := dir.ReadFile(gitIgnore)
	if err != nil {
		return "", 0, err
	}
	text := string(b)
	if strings.IndexByte(text, 0) >= 0 {
		return "", 0, errFileInTheWay
	}
	return text, info.Mode().Perm(), nil
}

// Write a sibling exclusively and recheck the existing file before swapping.
// Replacing the directory entry also leaves any hard links untouched.
func replaceIgnore(dir *os.Root, original, updated string, mode os.FileMode) (err error) {
	const lock = gitIgnore + ".lock"
	f, err := dir.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = dir.Remove(lock)
		}
	}()
	if _, err = f.WriteString(updated); err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = fsutil.Sync(f)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	current, perm, err := readIgnore(dir)
	if err != nil {
		return err
	}
	if current != original || perm != mode {
		return errFileInTheWay
	}
	return dir.Rename(lock, gitIgnore)
}

func ignoreContent(existing, file string) string {
	// CleanPath already forbids *, ? and backslash. A leading slash roots
	// the rule and makes a leading ! or # in the filename literal.
	output := "/" + strings.ReplaceAll(file, "[", "\\[")
	const staged = "/.enbu-????????????????.tmp"
	var listed, temp bool
	for line := range strings.SplitSeq(strings.TrimPrefix(existing, "\uFEFF"), "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch {
		case strings.HasPrefix(line, "!"):
			listed, temp = false, false
		case line == output:
			listed = true
		case line == staged:
			temp = true
		}
	}
	if listed && temp {
		return existing
	}
	newline := "\n"
	if strings.Contains(existing, "\r\n") {
		newline = "\r\n"
	}
	if existing != "" && !strings.HasSuffix(existing, "\n") {
		existing += newline
	}
	if !temp {
		existing += staged + newline
	}
	if !listed {
		existing += output + newline
	}
	return existing
}
