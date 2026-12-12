package selfupdate

import (
	"os"
	"strconv"
	"testing"
)

func TestProcessAliveRejectsTruncatedIDs(t *testing.T) {
	t.Parallel()
	if processAlive(-1) || processAlive(0) {
		t.Fatal("accepted a non-positive process ID")
	}
	if strconv.IntSize == 64 {
		aliased := int64(os.Getpid()) + 1<<32
		if processAlive(int(aliased)) {
			t.Fatal("a larger ID wrapped around to this process")
		}
	}
}
