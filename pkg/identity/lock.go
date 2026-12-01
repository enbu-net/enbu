package identity

import (
	"os"

	"github.com/enbu-net/enbu/pkg/fsutil"
)

// acquireCreationLock waits for the identity creation lock: a process creating
// the same identity finishes first, and this one then reuses its keys. Waiting
// also rides out a child process that briefly holds a copy of the descriptor
// between fork and exec.
func acquireCreationLock(path string) (*os.File, error) {
	return fsutil.LockFile(path, true)
}
