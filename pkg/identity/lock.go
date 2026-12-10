package identity

import (
	"context"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

// acquireCreationLock waits for the identity creation lock, until ctx ends:
// a process creating the same identity finishes first, and this one then
// reuses its keys. Waiting also rides out a child process that briefly holds
// a copy of the descriptor between fork and exec.
func acquireCreationLock(ctx context.Context, c clock.Clock, path string) (*fsutil.Lock, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return fsutil.LockFileContext(ctx, c, root, filepath.Base(path))
}
