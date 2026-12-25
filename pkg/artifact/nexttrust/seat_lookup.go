package nexttrust

import (
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type SeatObservation uint8

const (
	SeatUnknown SeatObservation = iota
	SeatNotIndexed
	SeatNotInReferencedPage
	SeatActiveObservation
	SeatSuspendedObservation
)

// SeatLookupProof checks the exact plaintext index and, when selected,
// page Pack under a checked signed Anchor. It verifies only lookup shape,
// not active Grant, roster rights, key-tree path or possession of a key.
// Missing from a selected page is not a proof of a well-formed whole
// roster/index or an authorization to delete other data.
type SeatLookupProof struct {
	anchor *AnchorProof
	device nextwire.DeviceID
	state  SeatObservation
	leaf   uint64
	pause  nextwire.PauseID
}

func (p *SeatLookupProof) State() SeatObservation {
	if p == nil || !p.anchor.valid() {
		return SeatUnknown
	}
	return p.state
}
func (p *SeatLookupProof) ObservedDevice() (nextwire.DeviceID, bool) {
	if p.State() == SeatUnknown {
		return nextwire.DeviceID{}, false
	}
	return p.device, true
}
func (p *SeatLookupProof) Leaf() (uint64, bool) {
	if p.State() != SeatActiveObservation {
		return 0, false
	}
	return p.leaf, true
}
func (p *SeatLookupProof) Pause() (nextwire.PauseID, bool) {
	if p.State() != SeatSuspendedObservation {
		return nextwire.PauseID{}, false
	}
	return p.pause, true
}

// CheckSeatLookup authenticates outer Pack object addresses and headers
// against the exact signed Anchor/index, then decodes the plaintext
// payloads directly (no caller-supplied plaintext). Prefix routing uses
// one binary search followed by full-ID search in the selected page.
// The selected page's exact first fence and exclusive next fence prevent
// a collision across its upper boundary. Other pages are not fetched;
// whole index completeness, membership, decrypt and pin gates are separate.
func CheckSeatLookup(anchor *AnchorProof, device nextwire.DeviceID, indexPack, pagePack []byte, maxPackBytes, maxPayloadBytes int) (*SeatLookupProof, error) {
	if !anchor.valid() {
		return nil, artifact.ErrInvalid
	}
	index, err := checkExactPack(anchor, anchor.body.Keys.Seats, nextwire.SeatIndex, indexPack, maxPackBytes)
	if err != nil {
		return nil, err
	}
	refs, err := nextwire.DecodeSeatIndex(index.Payload, maxPayloadBytes)
	if err != nil {
		return nil, err
	}
	i, ok := nextwire.FindSeatPage(refs, device)
	out := &SeatLookupProof{anchor: anchor, device: device, state: SeatNotIndexed}
	if !ok {
		if pagePack != nil {
			return nil, ErrReference
		}
		return out, nil
	}
	page, err := checkExactPack(anchor, refs[i].Page, nextwire.SeatPage, pagePack, maxPackBytes)
	if err != nil {
		return nil, err
	}
	seats, err := nextwire.DecodeSeatPage(page.Payload, maxPayloadBytes)
	if err != nil {
		return nil, err
	}
	if err = nextwire.CheckSeatPageFences(refs, i, seats); err != nil {
		return nil, err
	}
	seat, ok := nextwire.FindSeat(seats, device)
	if !ok {
		out.state = SeatNotInReferencedPage
		return out, nil
	}
	if seat.Leaf == nil {
		out.state = SeatSuspendedObservation
		out.pause = *seat.Pause
		return out, nil
	}
	out.state = SeatActiveObservation
	out.leaf = *seat.Leaf
	return out, nil
}

func checkExactPack(anchor *AnchorProof, expected nextwire.ObjectID, kind nextwire.ContentKind, wire []byte, limit int) (*nextwire.Pack, error) {
	pack, id, err := nextwire.DecodePack(wire, limit)
	if err != nil {
		return nil, err
	}
	if id != expected {
		return nil, ErrReference
	}
	if pack.Workspace != anchor.body.Workspace || pack.Scope != anchor.body.Scope || pack.Content != kind {
		return nil, ErrLink
	}
	return pack, nil
}
