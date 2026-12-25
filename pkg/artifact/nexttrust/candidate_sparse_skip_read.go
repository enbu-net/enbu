package nexttrust

import (
	"context"
	"math/bits"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// CandidateKnownAnchorDirectory is only an immutable internal exact
// locator index. It is not a normative durable directory, proof of
// provider discovery or of Anchor/Grant authorization.
type CandidateKnownAnchorDirectory struct {
	entries map[nextwire.RecordRef]CandidateFixtureLocator
}

func NewCandidateKnownAnchorDirectory(locators []CandidateFixtureLocator, limit int) (*CandidateKnownAnchorDirectory, error) {
	if limit < 1 || limit > 8192 || len(locators) > limit {
		return nil, nextwire.ErrPayloadBudget
	}
	out := &CandidateKnownAnchorDirectory{entries: make(map[nextwire.RecordRef]CandidateFixtureLocator, len(locators))}
	for i := range locators {
		loc := &locators[i]
		if candidateOwner(loc, loc.Owner, CandidateFixtureAnchorControl) != nil || loc.Root != fixtureRootAddress(loc.Role, loc.Owner) {
			return nil, ErrReference
		}
		if _, ok := out.entries[loc.Owner]; ok {
			return nil, ErrReference
		}
		out.entries[loc.Owner] = *loc
	}
	return out, nil
}

// CandidateSparseSkipObservation is only the actual same-Grant signed
// path result. Grant activation, revocation/current rights, newest-head
// discovery, fork remediation and pin advancement are separate.
type CandidateSparseSkipObservation struct {
	Relation                    PinRelation
	TargetSequence, PinSequence uint64
	SignedAnchorReads           int
}

// ReadCandidateSparseSameTermPath verifies the actual declared exact
// Grant and authority card, then reads only the target Anchor and the
// greedy signed path to the already verified pin. The supplied target
// is a candidate, not a claim of newest provider state.
func ReadCandidateSparseSameTermPath(ctx context.Context, source *CandidateFixtureOCIReader, pin *AnchorProof, grantLoc *CandidateFixtureLocator, directory *CandidateKnownAnchorDirectory, target *nextwire.RecordRef, targetSeq uint64, limit int) (*CandidateSparseSkipObservation, error) {
	if source == nil || !pin.valid() || grantLoc == nil || directory == nil || target == nil || targetSeq < pin.body.Seq || grantLoc.Owner != pin.grant.ref || grantLoc.Role != CandidateFixtureGrantRecord {
		return nil, artifact.ErrInvalid
	}
	reader, err := source.candidateOperation()
	if err != nil {
		return nil, err
	}
	raw, err := candidateRecord(ctx, reader, grantLoc, CandidateFixtureGrantRecord, limit)
	if err != nil {
		return nil, err
	}
	grant, err := CheckGrant(pin.grant.root, pin.grant.previous, pin.grant.ref, raw, limit)
	if err != nil {
		return nil, err
	}
	card, err := reader.Get(ctx, grantLoc, nextwire.ObjectID(grant.body.Authority), limit)
	if err != nil {
		return nil, err
	}
	return readCandidateSparsePath(ctx, reader, pin, grant, card, directory, target, targetSeq, limit)
}
func readCandidateSparsePath(ctx context.Context, reader candidateObjectReader, pin *AnchorProof, grant *GrantProof, card []byte, directory *CandidateKnownAnchorDirectory, target *nextwire.RecordRef, targetSeq uint64, limit int) (*CandidateSparseSkipObservation, error) {
	bound := bits.Len64(targetSeq-pin.body.Seq) + 1
	path := make([]*AnchorProof, 0, bound)
	expected := *target
	seq := targetSeq
	for {
		if len(path) >= bound {
			return nil, ErrLink
		}
		loc, ok := directory.entries[expected]
		if !ok {
			return nil, ErrReference
		}
		raw, err := candidateRecord(ctx, reader, &loc, CandidateFixtureAnchorControl, limit)
		if err != nil {
			return nil, err
		}
		proof, err := CheckAnchor(grant, expected, raw, card, limit)
		if err != nil {
			return nil, err
		}
		if proof.body.Seq != seq {
			return nil, ErrLink
		}
		if len(path) > 0 {
			if err = checkGreedyLink(pin.body.Seq, path[len(path)-1], proof); err != nil {
				return nil, err
			}
		}
		path = append(path, proof)
		if seq == pin.body.Seq {
			break
		}
		i := bits.Len64(seq-pin.body.Seq) - 1
		if i >= len(proof.body.Keys.Skips) {
			return nil, ErrReference
		}
		expected = proof.body.Keys.Skips[i]
		seq -= uint64(1) << i
	}
	relation, err := CheckSameTermPath(pin, path)
	if err != nil {
		return nil, err
	}
	return &CandidateSparseSkipObservation{Relation: relation, TargetSequence: targetSeq, PinSequence: pin.body.Seq, SignedAnchorReads: len(path)}, nil
}
