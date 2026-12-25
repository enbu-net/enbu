package nextwire

import (
	"bytes"
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact"
)

// Reader cap follows protocol.cddl. keys.md and the load simulator
// prefer pages of 64 seats for the writer; it is not a wire rejection of
// 65..256 seats. Resolve the prose/CDDL discrepancy before activation.
const (
	MaxSeatPageSeats       = 256
	PreferredSeatPageSeats = 64
	MaxSeatIndexRefs       = 4096
)

type SeatFence artifact.ID
type PauseID artifact.ID

type SeatRef struct {
	_     struct{} `cbor:",toarray"`
	First SeatFence
	Page  ObjectID
}

type Seat struct {
	_      struct{} `cbor:",toarray"`
	Device DeviceID
	Leaf   *uint64
	Pause  *PauseID
}

func DeviceSeatFence(id DeviceID) SeatFence {
	return SeatFence(id[:16])
}

func validSeatIndex(refs []SeatRef) bool {
	if refs == nil || len(refs) > MaxSeatIndexRefs {
		return false
	}
	seen := make(map[ObjectID]bool, len(refs))
	for i, r := range refs {
		if seen[r.Page] || (i > 0 && bytes.Compare(refs[i-1].First[:], r.First[:]) >= 0) {
			return false
		}
		seen[r.Page] = true
	}
	return true
}

func EncodeSeatIndex(refs []SeatRef, limit int) ([]byte, error) {
	if !validSeatIndex(refs) {
		return nil, artifact.ErrInvalid
	}
	return artifact.EncodeBounded(refs, limit)
}

func DecodeSeatIndex(wire []byte, limit int) ([]SeatRef, error) {
	var refs []SeatRef
	if err := artifact.DecodeBounded(wire, &refs, limit); err != nil {
		return nil, err
	}
	if !validSeatIndex(refs) {
		return nil, artifact.ErrInvalid
	}
	return refs, nil
}

func validSeatPage(seats []Seat) bool {
	if seats == nil || len(seats) > MaxSeatPageSeats {
		return false
	}
	for i, s := range seats {
		// A suspended seat has no leaf and remembers its pause ID; an
		// active seat has a leaf and never keeps that pause.
		if (s.Leaf == nil) != (s.Pause != nil) || (i > 0 && bytes.Compare(seats[i-1].Device[:], s.Device[:]) >= 0) {
			return false
		}
	}
	return true
}

func EncodeSeatPage(seats []Seat, limit int) ([]byte, error) {
	if !validSeatPage(seats) {
		return nil, artifact.ErrInvalid
	}
	return artifact.EncodeBounded(seats, limit)
}

func DecodeSeatPage(wire []byte, limit int) ([]Seat, error) {
	var seats []Seat
	if err := artifact.DecodeBounded(wire, &seats, limit); err != nil {
		return nil, err
	}
	if !validSeatPage(seats) {
		return nil, artifact.ErrInvalid
	}
	return seats, nil
}

// FindSeatPage finds the ordered fence not above the device's prefix.
// A missing fence is an index observation only; actual page contents
// and the referenced Pack need verification before use.
func FindSeatPage(refs []SeatRef, device DeviceID) (int, bool) {
	f := DeviceSeatFence(device)
	i := sort.Search(len(refs), func(i int) bool { return bytes.Compare(refs[i].First[:], f[:]) > 0 }) - 1
	return i, i >= 0
}

// CheckSeatPageFences rejects a prefix collision across page boundaries.
// A first-16-byte collision *within* one page is unambiguous because
// seats retain their full 48-byte ID and strict full-ID order. A seat
// whose prefix equals the next page's fence would otherwise be routed
// to the wrong page, even if the index fences themselves are distinct.
// The caller must supply refs from the validated exact SeatIndex and
// page bytes from the matching Pack.
func CheckSeatPageFences(refs []SeatRef, index int, seats []Seat) error {
	if !validSeatIndex(refs) || index < 0 || index >= len(refs) || !validSeatPage(seats) || len(seats) == 0 {
		return artifact.ErrInvalid
	}
	if DeviceSeatFence(seats[0].Device) != refs[index].First {
		return artifact.ErrInvalid
	}
	if index+1 < len(refs) {
		last := DeviceSeatFence(seats[len(seats)-1].Device)
		if bytes.Compare(last[:], refs[index+1].First[:]) >= 0 {
			return artifact.ErrInvalid
		}
	}
	return nil
}

// FindSeat looks up a full device ID in a validated ordered page.
func FindSeat(seats []Seat, id DeviceID) (Seat, bool) {
	i := sort.Search(len(seats), func(i int) bool { return bytes.Compare(seats[i].Device[:], id[:]) >= 0 })
	if i == len(seats) || seats[i].Device != id {
		return Seat{}, false
	}
	return seats[i], true
}
