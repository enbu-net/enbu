package nexttrust

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestCandidateSeatPageSplitKeepsPrefixGroup(t *testing.T) {
	t.Parallel()
	seats := make([]nextwire.Seat, 65)
	for i := range seats {
		seats[i].Device[0] = byte(i)
		slot := uint64(i)
		seats[i].Leaf = &slot
	}
	seats[32].Device[0] = 31
	seats[32].Device[47] = 1
	split, err := candidateSeatSplitBoundary(seats)
	if err != nil || split != 31 && split != 33 {
		t.Fatal(split, err)
	}
	for i := range seats {
		seats[i].Device = nextwire.DeviceID{}
		seats[i].Device[47] = byte(i)
	}
	if split, err = candidateSeatSplitBoundary(seats); split != 0 || !errors.Is(err, ErrHandoverUnsupported) {
		t.Fatal(split, err)
	}
}
