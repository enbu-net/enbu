package nextwire_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestSeatIndependentVectorsAndFullIDs(t *testing.T) {
	t.Parallel()
	var active, suspended nextwire.Seat
	copy(active.Device[:], bytes.Repeat([]byte{0x11}, 32))
	leaf := uint64(0)
	active.Leaf = &leaf
	copy(suspended.Device[:], bytes.Repeat([]byte{0x22}, 32))
	var pause nextwire.PauseID
	copy(pause[:], bytes.Repeat([]byte{0x33}, 16))
	suspended.Pause = &pause
	seats := []nextwire.Seat{active, suspended}
	wire, err := nextwire.EncodeSeatPage(seats, rosterLimit)
	if err != nil {
		t.Fatal(err)
	}
	want := "82835820" + hex.EncodeToString(active.Device[:]) + "00f6835820" + hex.EncodeToString(suspended.Device[:]) + "f650" + hex.EncodeToString(pause[:])
	if hex.EncodeToString(wire) != want {
		t.Fatalf("got %x want %s", wire, want)
	}
	decoded, err := nextwire.DecodeSeatPage(wire, len(wire))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := nextwire.FindSeat(decoded, active.Device)
	if !ok || got.Leaf == nil || *got.Leaf != 0 || got.Pause != nil {
		t.Fatal(got, ok)
	}
	got, ok = nextwire.FindSeat(decoded, suspended.Device)
	if !ok || got.Leaf != nil || got.Pause == nil || *got.Pause != pause {
		t.Fatal(got, ok)
	}
	f := nextwire.DeviceSeatFence(active.Device)
	var page nextwire.ObjectID
	copy(page[:], bytes.Repeat([]byte{0x44}, 32))
	refs := []nextwire.SeatRef{{First: f, Page: page}}
	index, err := nextwire.EncodeSeatIndex(refs, rosterLimit)
	if err != nil {
		t.Fatal(err)
	}
	want = "818250" + hex.EncodeToString(f[:]) + "5820" + hex.EncodeToString(page[:])
	if hex.EncodeToString(index) != want {
		t.Fatalf("got %x want %s", index, want)
	}
	if _, err := nextwire.DecodeSeatIndex(index, len(index)); err != nil {
		t.Fatal(err)
	}
}

func TestSeatPageCapsAndInvalidShapes(t *testing.T) {
	t.Parallel()
	leaf := uint64(1)
	var pause nextwire.PauseID
	for _, n := range []int{0, 1, 63, 64, 65, 256} {
		seats := make([]nextwire.Seat, n)
		for i := range seats {
			seats[i].Device[0], seats[i].Device[1] = byte(i>>8), byte(i)
			seats[i].Leaf = &leaf
		}
		wire, err := nextwire.EncodeSeatPage(seats, rosterLimit)
		if n > nextwire.MaxSeatPageSeats {
			if !errors.Is(err, artifact.ErrInvalid) {
				t.Fatal(err)
			}
			// A longer page from another writer is refused as well.
			raw, err := artifact.EncodeBounded(seats, rosterLimit)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := nextwire.DecodeSeatPage(raw, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
				t.Fatal(n, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if decoded, err := nextwire.DecodeSeatPage(wire, rosterLimit); err != nil || len(decoded) != n {
			t.Fatal(decoded, err)
		}
	}
	for _, seats := range [][]nextwire.Seat{
		{{Device: nextwire.DeviceID{1}, Leaf: &leaf, Pause: &pause}}, {{Device: nextwire.DeviceID{1}}},
		{{Device: nextwire.DeviceID{1}, Leaf: &leaf}, {Device: nextwire.DeviceID{1}, Pause: &pause}},
		{{Device: nextwire.DeviceID{2}, Leaf: &leaf}, {Device: nextwire.DeviceID{1}, Pause: &pause}},
	} {
		if _, err := nextwire.EncodeSeatPage(seats, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
			t.Fatal(err)
		}
		raw, err := artifact.EncodeBounded(seats, rosterLimit)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := nextwire.DecodeSeatPage(raw, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
			t.Fatal(err)
		}
	}
	for _, wire := range [][]byte{{0xf6}, {0x98, 0}} {
		if _, err := nextwire.DecodeSeatPage(wire, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
			t.Fatal(err)
		}
	}
}

func TestSeatFenceCollisionsAndRouting(t *testing.T) {
	t.Parallel()
	leaf := uint64(0)
	first := nextwire.DeviceID{1}
	samePrefix := first
	samePrefix[31] = 1
	boundary := nextwire.DeviceID{2}
	crossesBoundary := boundary
	crossesBoundary[31] = 1
	refs := []nextwire.SeatRef{{First: nextwire.DeviceSeatFence(first), Page: nextwire.ObjectID{1}}, {First: nextwire.DeviceSeatFence(boundary), Page: nextwire.ObjectID{2}}}
	seats := []nextwire.Seat{{Device: first, Leaf: &leaf}, {Device: samePrefix, Leaf: &leaf}}
	if err := nextwire.CheckSeatPageFences(refs, 0, seats); err != nil {
		t.Fatal(err)
	}
	if _, ok := nextwire.FindSeat(seats, samePrefix); !ok {
		t.Fatal("equal-prefix distinct full ID lost")
	}
	if i, ok := nextwire.FindSeatPage(refs, samePrefix); !ok || i != 0 {
		t.Fatal(i, ok)
	}
	if i, ok := nextwire.FindSeatPage(refs, crossesBoundary); !ok || i != 1 {
		t.Fatal(i, ok)
	}
	if _, ok := nextwire.FindSeatPage(refs, nextwire.DeviceID{}); ok {
		t.Fatal("below first fence")
	}
	if err := nextwire.CheckSeatPageFences(refs, 0, append(seats, nextwire.Seat{Device: crossesBoundary, Leaf: &leaf})); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	if err := nextwire.CheckSeatPageFences(refs, 1, seats); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	for _, bad := range [][]nextwire.SeatRef{{refs[1], refs[0]}, {refs[0], refs[0]}, {{First: refs[0].First, Page: refs[0].Page}, {First: refs[1].First, Page: refs[0].Page}}} {
		if _, err := nextwire.EncodeSeatIndex(bad, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
			t.Fatal(err)
		}
	}
}
