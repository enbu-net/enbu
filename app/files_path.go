package app

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// checkWritablePath refuses links and any existing component the native
// filesystem resolves to one of the protected portable spellings. The latter
// guards case rules that Unicode's portable tables do not describe.
func checkWritablePath(root *os.Root, name string) error {
	if err := checkNoLinks(root, name); err != nil {
		return err
	}
	segments := strings.Split(name, "/")
	for i := range segments {
		prefix := path.Join(segments[:i+1]...)
		info, err := root.Lstat(filepath.FromSlash(prefix))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		parent := "."
		if i > 0 {
			parent = path.Join(segments[:i]...)
		}
		blocked, err := nativeAlias(root, parent, segments[i], info, protectedSegments)
		if err != nil {
			return err
		}
		if !blocked && i == len(segments)-1 {
			blocked, err = nativeAlias(root, parent, segments[i], info, protectedNames)
			if err != nil {
				return err
			}
		}
		if !blocked && len(segments) == 1 {
			blocked, err = sameNativeFile(root, parent, segments[i], info, "enbu.toml")
			if err != nil {
				return err
			}
		}
		if blocked {
			return errFileInTheWay
		}
	}
	return nil
}

func nativeAlias(root *os.Root, parent, segment string, info fs.FileInfo, protected map[string]bool) (bool, error) {
	for name := range protected {
		same, err := sameNativeFile(root, parent, segment, info, name)
		if err != nil || same {
			return same, err
		}
	}
	return false, nil
}

func sameNativeFile(root *os.Root, parent, segment string, info fs.FileInfo, protected string) (bool, error) {
	// Supported native case mappings are one rune to one rune. This avoids
	// filesystem calls for protected spellings this segment cannot alias.
	if utf8.RuneCountInString(segment) != len(protected) {
		return false, nil
	}
	other, err := root.Lstat(filepath.FromSlash(path.Join(parent, protected)))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(info, other), nil
}
