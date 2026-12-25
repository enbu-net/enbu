package nexttrust_test

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func seatPack(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, kind nextwire.ContentKind, payload []byte) ([]byte, nextwire.ObjectID) {
	t.Helper()
	wire, id, err := nextwire.EncodePack(r.Workspace(), scope, kind, payload, limit)
	if err != nil {
		t.Fatal(err)
	}
	return wire, id
}
func seatPagePack(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, seats ...nextwire.Seat) ([]byte, nextwire.ObjectID) {
	t.Helper()
	payload, err := nextwire.EncodeSeatPage(append([]nextwire.Seat{}, seats...), limit)
	if err != nil {
		t.Fatal(err)
	}
	return seatPack(t, r, scope, nextwire.SeatPage, payload)
}
func seatIndexPin(t *testing.T, r *nexttrust.RootProof, g *nexttrust.GrantProof, authority testDevice, refs ...nextwire.SeatRef) (*nexttrust.AnchorProof, []byte) {
	t.Helper()
	payload, err := nextwire.EncodeSeatIndex(append([]nextwire.SeatRef{}, refs...), limit)
	if err != nil {
		t.Fatal(err)
	}
	wire, id := seatPack(t, r, nextwire.ScopeID{1}, nextwire.SeatIndex, payload)
	a, _, err := nextwire.DecodeAnchorBody(anchorBody(t, r, g, 0, nil, []nextwire.RecordRef{}), limit)
	if err != nil {
		t.Fatal(err)
	}
	a.Keys.Seats = id
	body, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	return anchor(t, g, body, authority), wire
}

func TestSeatLookupExactSignedIndexAndPage(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, r, nil, 1, d[1], d[0])
	scope := nextwire.ScopeID{1}
	first := nextwire.DeviceID{1}
	equalPrefix := first
	equalPrefix[47] = 1
	other := nextwire.DeviceID{2}
	leaf := uint64(0)
	pause := nextwire.PauseID{1}
	p, pid := seatPagePack(t, r, scope, nextwire.Seat{Device: first, Leaf: &leaf}, nextwire.Seat{Device: equalPrefix, Pause: &pause})
	q, qid := seatPagePack(t, r, scope, nextwire.Seat{Device: other, Leaf: &leaf})
	pin, index := seatIndexPin(t, r, g, d[1], nextwire.SeatRef{First: nextwire.DeviceSeatFence(first), Page: pid}, nextwire.SeatRef{First: nextwire.DeviceSeatFence(other), Page: qid})
	lookup := func(device nextwire.DeviceID, page []byte, want nexttrust.SeatObservation) *nexttrust.SeatLookupProof {
		t.Helper()
		proof, err := nexttrust.CheckSeatLookup(pin, device, index, page, limit, limit)
		if err != nil || proof.State() != want {
			t.Fatal(proof, err, want)
		}
		if id, ok := proof.ObservedDevice(); !ok || id != device {
			t.Fatal(id, ok)
		}
		return proof
	}
	if leaf, ok := lookup(first, p, nexttrust.SeatActiveObservation).Leaf(); !ok || leaf != 0 {
		t.Fatal(leaf, ok)
	}
	if v, ok := lookup(equalPrefix, p, nexttrust.SeatSuspendedObservation).Pause(); !ok || v != pause {
		t.Fatal(v, ok)
	}
	if _, ok := lookup(equalPrefix, p, nexttrust.SeatSuspendedObservation).Leaf(); ok {
		t.Fatal("suspended seat reported leaf")
	}
	missing := first
	missing[47] = 2
	lookup(missing, p, nexttrust.SeatNotInReferencedPage)
	lookup(nextwire.DeviceID{}, nil, nexttrust.SeatNotIndexed)
	if _, err := nexttrust.CheckSeatLookup(pin, first, index, q, limit, limit); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	wrongIndex, _ := seatPack(t, r, scope, nextwire.SeatIndex, []byte{0x80})
	if _, err := nexttrust.CheckSeatLookup(pin, first, wrongIndex, p, limit, limit); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	if _, err := nexttrust.CheckSeatLookup(pin, nextwire.DeviceID{}, index, p, limit, limit); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	if _, err := nexttrust.CheckSeatLookup(pin, first, index, nil, limit, limit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	if (&nexttrust.SeatLookupProof{}).State() != nexttrust.SeatUnknown {
		t.Fatal("zero proof usable")
	}
}

func TestSeatLookupRejectsBoundaryCollisionAndWrongHeader(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, r, nil, 1, d[1], d[0])
	scope := nextwire.ScopeID{1}
	leaf := uint64(1)
	first, next := nextwire.DeviceID{1}, nextwire.DeviceID{2}
	cross := next
	cross[47] = 1
	p, pid := seatPagePack(t, r, scope, nextwire.Seat{Device: first, Leaf: &leaf}, nextwire.Seat{Device: cross, Leaf: &leaf})
	_, qid := seatPagePack(t, r, scope, nextwire.Seat{Device: next, Leaf: &leaf})
	pin, index := seatIndexPin(t, r, g, d[1], nextwire.SeatRef{First: nextwire.DeviceSeatFence(first), Page: pid}, nextwire.SeatRef{First: nextwire.DeviceSeatFence(next), Page: qid})
	if _, err := nexttrust.CheckSeatLookup(pin, first, index, p, limit, limit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	wrong, wrongID := seatPagePack(t, r, nextwire.ScopeID{2}, nextwire.Seat{Device: first, Leaf: &leaf})
	pin, index = seatIndexPin(t, r, g, d[1], nextwire.SeatRef{First: nextwire.DeviceSeatFence(first), Page: wrongID})
	if _, err := nexttrust.CheckSeatLookup(pin, first, index, wrong, limit, limit); !errors.Is(err, nexttrust.ErrLink) {
		t.Fatal(err)
	}
	pin, index = seatIndexPin(t, r, g, d[1])
	proof, err := nexttrust.CheckSeatLookup(pin, first, index, nil, limit, limit)
	if err != nil || proof.State() != nexttrust.SeatNotIndexed {
		t.Fatal(proof, err)
	}
}
