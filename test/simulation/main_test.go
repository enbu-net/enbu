package simulation

import (
	"os"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"
)

// TestMain turns file syncs off, since a simulated device never loses power
// through the operating system, and keeps temporary files in memory: neither
// changes an outcome, only how long the file system takes.
func TestMain(m *testing.M) {
	os.Exit(apptest.RunInMemory(m.Run))
}
