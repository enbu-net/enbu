//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly && !windows

package fsutil

import (
	"errors"
	"os"
)

func lockFile(*os.File, bool) error {
	return errors.New("file locks are not supported on this platform")
}

// unlockFile releases nothing: closing the handle does.
func unlockFile(*os.File) error { return nil }

func lockBusy(error) bool { return false }
