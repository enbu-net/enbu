package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

// Runs serially, before the parallel tests: it turns syncs off and back on.
func TestSkipSyncInTestsTurnsSyncOff(t *testing.T) { //nolint:paralleltest // turns fsutil's sync off and back on
	t.Cleanup(func() { skipSync.Store(false) })
	f, err := os.Create(filepath.Join(t.TempDir(), "f"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Sync(f); err == nil {
		t.Fatal("syncing a closed file succeeded before SkipSyncInTests")
	}
	SkipSyncInTests()
	if err := Sync(f); err != nil {
		t.Fatalf("Sync after SkipSyncInTests = %v, want nil", err)
	}
	path := filepath.Join(t.TempDir(), "g")
	if err := WriteFileAtomic(path, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "data" {
		t.Fatalf("file = %q, %v", got, err)
	}
}
