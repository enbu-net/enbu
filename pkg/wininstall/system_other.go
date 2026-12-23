//go:build !windows

package wininstall

import "os"

// Locate finds this user's installation; elsewhere than Windows there is
// none.
func Locate() (Layout, error) {
	return Layout{}, ErrUnsupported
}

// renameNoReplace gives the file at from the name to, failing if to exists.
// A hard link never replaces what is at to; the old name goes afterwards.
func renameNoReplace(from, to string) error {
	if err := os.Link(from, to); err != nil {
		return err
	}
	return os.Remove(from)
}
