package apptest

import (
	"os"

	"github.com/enbu-net/enbu/pkg/fsutil"
)

// memoryDir is a RAM-backed directory on Linux. Tests create and rename many
// small files (head caches, checkpoints, names); on a disk each costs a
// journaled metadata write, which dominates simulation time.
const memoryDir = "/dev/shm"

// RunInMemory runs tests with file syncs off and with TMPDIR (and so
// t.TempDir) in a fresh directory under /dev/shm when that is a writable RAM
// disk. Nothing a test checks depends on where its
// files live, so this changes only how long the file system takes.
func RunInMemory(run func() int) int {
	fsutil.SkipSyncInTests()
	if info, err := os.Stat(memoryDir); err != nil || !info.IsDir() {
		return run()
	}
	dir, err := os.MkdirTemp(memoryDir, "enbu-test-")
	if err != nil {
		return run()
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.Setenv("TMPDIR", dir); err != nil {
		panic(err)
	}
	return run()
}
