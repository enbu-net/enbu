package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// ReadCandidateSignedLocalCheckpoint independently reopens the exact
// saved candidate position. The expected pin is retained local state,
// not remote freshness. It verifies the local signature against the
// actual pinned authority card, then revalidates only selected required
// old administrative owners as they are encountered. It grants no new
// right, issues no material or pin, and does not detect whole valid
// local-state rollback or supply a cold-provider owner directory.
func ReadCandidateSignedLocalCheckpoint(ctx context.Context, source *CandidateDeltaFixtureReader, access *CandidatePinnedCheckpointAccess, expected *CandidatePinState, wire []byte, selected *nextwire.VersionID, b CandidateFixtureBudget) (*CandidatePinnedCheckpointObservation, error) {
	if source == nil || source.source == nil || access == nil || access.Identity == nil || !expected.valid() {
		return nil, artifact.ErrInvalid
	}
	body, _, err := decodeCandidateLocalCheckpoint(wire)
	if err != nil {
		return nil, err
	}
	pin := &body.Pin.Value
	if body.Pin != *expected || access.Genesis != pin.Root || access.Root.Owner != pin.Root || access.Grant.Owner != pin.Grant || access.Device != pin.Device {
		return nil, ErrCandidatePinIdentity
	}
	return secretmem.Run(func() (*CandidatePinnedCheckpointObservation, error) {
		reader, err := source.source.candidateOperation()
		if err != nil {
			return nil, err
		}
		anchor, snapshot := body.Anchor.locator(), body.Snapshot.locator()
		in := &CandidateFixtureInput{Genesis: access.Genesis, Root: access.Root, Grant: access.Grant, Anchor: anchor, Snapshot: snapshot, Device: access.Device, Identity: access.Identity}
		trust, err := checkCandidatePublicTrustAtSequence(ctx, reader, in, pin.Sequence, b)
		if err != nil {
			return nil, err
		}
		checked, err := VerifyCandidateSignedLocalCheckpoint(wire, trust.cardWire, expected)
		if err != nil {
			return nil, err
		}
		current, err := newCandidateRetainedCheckpointReader(source, reader, trust, checked.state, b.MaxRecordBytes)
		if err != nil {
			return nil, err
		}
		return candidateReadExactPinnedData(ctx, current, trust, access.Identity, pin, &snapshot, selected, b)
	})
}

type candidateRetainedCheckpointReader struct {
	base        candidateObjectReader
	trust       *candidateInitialTrust
	current     CandidateFixtureLocator
	binding     CandidateDeltaControlBinding
	owners      map[nextwire.RecordRef]candidateLocalCheckpointOwner
	checked     map[nextwire.RecordRef]bool
	recordLimit int
}

func newCandidateRetainedCheckpointReader(source *CandidateDeltaFixtureReader, base candidateObjectReader, trust *candidateInitialTrust, state *candidateLocalCheckpointBody, recordLimit int) (*candidateRetainedCheckpointReader, error) {
	current := state.Anchor.locator()
	binding, ok := source.byFull[current]
	if !ok || binding.Full != current || binding.Owned != current || trust.anchor.ref != current.Owner {
		return nil, ErrReference
	}
	owners := make(map[nextwire.RecordRef]candidateLocalCheckpointOwner, len(state.Owners))
	for i := range state.Owners {
		o := state.Owners[i]
		owners[o.Location.Owner] = o
	}
	return &candidateRetainedCheckpointReader{base: base, trust: trust, current: current, binding: binding, owners: owners, checked: make(map[nextwire.RecordRef]bool), recordLimit: recordLimit}, nil
}
func (r *candidateRetainedCheckpointReader) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	if loc == nil {
		return nil, artifact.ErrInvalid
	}
	if *loc != r.current {
		return r.base.Get(ctx, loc, id, maxBytes)
	}
	owner, ok := r.binding.Retained[id]
	if !ok {
		return r.base.Get(ctx, &r.current, id, maxBytes)
	}
	if err := r.checkOwner(ctx, &owner); err != nil {
		return nil, err
	}
	return r.base.Get(ctx, &owner, id, maxBytes)
}
func (r *candidateRetainedCheckpointReader) checkOwner(ctx context.Context, loc *CandidateFixtureLocator) error {
	o, ok := r.owners[loc.Owner]
	if !ok || o.Location.locator() != *loc || o.Sequence >= r.trust.anchor.body.Seq {
		return ErrReference
	}
	if r.checked[loc.Owner] {
		return nil
	}
	raw, err := candidateRecord(ctx, r.base, loc, CandidateFixtureAnchorControl, r.recordLimit)
	if err != nil {
		return err
	}
	proof, err := CheckAnchor(r.trust.grant, loc.Owner, raw, r.trust.cardWire, r.recordLimit)
	if err != nil {
		return err
	}
	if proof.body.Seq != o.Sequence || !sameTerm(proof, r.trust.anchor) {
		return ErrLink
	}
	// Local signature attests that this exact older record was independently
	// checked before the exact current pin was accepted. This fresh actual
	// object read verifies it again, not a global ancestry/discovery claim.
	r.checked[loc.Owner] = true
	return nil
}
