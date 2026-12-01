package simulation

import (
	"os"
	"testing"

	"github.com/enbu-net/enbu/pkg/fsutil"
)

// TestMain turns file syncs off: a simulated device never loses power through
// the operating system, so a sync changes no outcome and only costs time.
func TestMain(m *testing.M) {
	fsutil.SkipSyncInTests()
	os.Exit(m.Run())
}
