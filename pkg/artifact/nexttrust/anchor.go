package nexttrust

import (
	"math/bits"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// AnchorProof verifies the appointed device's signature and the exact
// Grant reference. It proves neither current Grant activation nor the
// snapshot, keys, roster/revocation, recovery or durable pin.
type AnchorProof struct {
	ref   nextwire.RecordRef
	grant *GrantProof
	body  *nextwire.Anchor
}

func (a *AnchorProof) valid() bool { return a != nil && a.grant.valid() && a.body != nil }

func (a *AnchorProof) Ref() nextwire.RecordRef { return a.ref }
func (a *AnchorProof) Seq() uint64             { return a.body.Seq }

// CheckAnchor checks a supplied exact authority card, one signature and
// local first-Anchor shape. A normal handover's actual base descendance
// and emergency membership commitment require additional proofs.
func CheckAnchor(grant *GrantProof, expected nextwire.RecordRef, wire, cardWire []byte, limit int) (*AnchorProof, error) {
	if !grant.valid() {
		return nil, artifact.ErrInvalid
	}
	envelope, err := checkedEnvelope(nextwire.AnchorStatement, expected, wire, limit)
	if err != nil {
		return nil, err
	}
	a, _, err := nextwire.DecodeAnchorBody(envelope.Body, limit)
	if err != nil {
		return nil, err
	}
	if a.Grant != grant.ref {
		return nil, ErrReference
	}
	if a.Workspace != grant.body.Workspace || a.Scope != grant.body.Scope {
		return nil, ErrLink
	}
	if a.Seq == 0 && (grant.body.Base == nil) != (a.Previous == nil) {
		return nil, ErrLink
	}
	card, id, err := nextwire.DecodeDeviceCard(cardWire, limit)
	if err != nil {
		return nil, err
	}
	if id != grant.body.Authority {
		return nil, artifact.ErrAuthority
	}
	if err := envelope.Verifier.Verify(envelope.Signatures[0], card); err != nil {
		return nil, err
	}
	return &AnchorProof{ref: expected, grant: grant, body: a}, nil
}

func sameTerm(a, b *AnchorProof) bool {
	return a.valid() && b.valid() && a.grant.ref.Statement == b.grant.ref.Statement
}

func AnchorSiblingFork(a, b *AnchorProof) bool {
	return sameTerm(a, b) && a.body.Seq == b.body.Seq && a.ref.Statement != b.ref.Statement
}

type PinRelation uint8

const (
	Unknown PinRelation = iota
	SameStatement
	DescendsFromPin
	ForkAtPin
)

// CheckSameTermPath checks the greedy skip path from the newest supplied
// Anchor to the pin's exact sequence. Every followed link validates both
// object and statement ID. The final compared pin statement may have a
// different valid envelope. A missing/malformed link is not a fork verdict.
// This classifies only the link proof: never moves a pin.
func CheckSameTermPath(pin *AnchorProof, path []*AnchorProof) (PinRelation, error) {
	if !pin.valid() || len(path) == 0 || !sameTerm(path[0], pin) {
		return Unknown, ErrLink
	}
	if path[0].body.Seq < pin.body.Seq ||
		len(path) > bits.Len64(path[0].body.Seq-pin.body.Seq)+1 {
		return Unknown, ErrLink
	}
	for i := 0; i+1 < len(path); i++ {
		if err := checkGreedyLink(pin.body.Seq, path[i], path[i+1]); err != nil {
			return Unknown, err
		}
	}
	last := path[len(path)-1]
	if last.body.Seq != pin.body.Seq {
		return Unknown, ErrLink
	}
	if last.ref.Statement != pin.ref.Statement {
		return ForkAtPin, nil
	}
	if path[0].body.Seq == pin.body.Seq {
		return SameStatement, nil
	}
	return DescendsFromPin, nil
}

func checkGreedyLink(pinSeq uint64, newer, older *AnchorProof) error {
	if !sameTerm(newer, older) || newer.body.Seq <= pinSeq {
		return ErrLink
	}
	index := bits.Len64(newer.body.Seq-pinSeq) - 1
	if older.body.Seq != newer.body.Seq-(uint64(1)<<index) {
		return ErrLink
	}
	if index >= len(newer.body.Keys.Skips) || newer.body.Keys.Skips[index] != older.ref {
		return ErrReference
	}
	return nil
}
