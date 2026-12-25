package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// CandidateSparseHandoverObservation classifies only an actual supplied
// normal handover whose old base is in the accepted pin term. The pinned
// signing Root remains the same. There is no activation/revocation,
// current-term, discovery or membership proof here.
type CandidateSparseHandoverObservation struct {
	Relation                                HandoverRelation
	OldTerm, NewTerm                        uint64
	BaseSequence, PreviousSequence          uint64
	VerifiedGrantReads, VerifiedAnchorReads int
}

// ReadCandidateSparseNormalHandover verifies the actual exact pinned
// Grant and all explicitly supplied, strictly succeeding signed Grants
// under its already checked Root. The successors may skip term numbers;
// their exact Previous links may not omit any issued Grant. It fetches
// only the new seq0 Anchor and the two relevant greedy paths. Emergency
// handover or a different signing Root needs a distinct proof.
func ReadCandidateSparseNormalHandover(ctx context.Context, source *CandidateFixtureOCIReader, pin *AnchorProof, pinnedGrant *CandidateFixtureLocator, successors []CandidateFixtureLocator, directory *CandidateKnownAnchorDirectory, firstRef nextwire.RecordRef, grantLimit, recordLimit int) (*CandidateSparseHandoverObservation, error) {
	if source == nil || !pin.valid() || pinnedGrant == nil || directory == nil ||
		grantLimit < 1 || grantLimit > 8192 || len(successors) < 1 || len(successors) > grantLimit ||
		candidateOwner(pinnedGrant, pin.grant.ref, CandidateFixtureGrantRecord) != nil {
		return nil, artifact.ErrInvalid
	}
	reader, err := source.candidateOperation()
	if err != nil {
		return nil, err
	}
	oldGrant, currentGrant, err := readCandidateGrantSuccession(ctx, reader, pin.grant, pinnedGrant, successors, recordLimit)
	if err != nil {
		return nil, err
	}
	first, err := readCandidateNormalHandoverFirst(ctx, reader, currentGrant, &successors[len(successors)-1], directory, firstRef, recordLimit)
	if err != nil {
		return nil, err
	}
	oldCard, err := reader.Get(ctx, pinnedGrant, nextwire.ObjectID(oldGrant.body.Authority), recordLimit)
	if err != nil {
		return nil, err
	}
	base, err := readCandidateKnownAnchor(ctx, reader, oldGrant, oldCard, directory, currentGrant.body.Base, recordLimit)
	if err != nil {
		return nil, err
	}
	basePath := []*AnchorProof{base}
	if base.body.Seq >= pin.body.Seq {
		basePath, err = readCandidateGreedyProofs(ctx, reader, pin.body.Seq, base, nil, oldGrant, oldCard, directory, recordLimit)
		if err != nil {
			return nil, err
		}
	}
	// An exact unchanged previous=base requires no repeated network read.
	previous := base
	if *first.body.Previous != base.ref {
		previous, err = readCandidateKnownAnchor(ctx, reader, oldGrant, oldCard, directory, first.body.Previous, recordLimit)
		if err != nil {
			return nil, err
		}
	}
	previousPath, err := readCandidateGreedyProofs(ctx, reader, base.body.Seq, previous, base, oldGrant, oldCard, directory, recordLimit)
	if err != nil {
		return nil, err
	}
	relation, err := CheckNormalHandover(pin, first, basePath, previousPath)
	if err != nil {
		return nil, err
	}
	reads := len(basePath) + len(previousPath) + 1
	if previousPath[len(previousPath)-1] == base {
		reads--
	}
	return &CandidateSparseHandoverObservation{Relation: relation, OldTerm: oldGrant.body.Term, NewTerm: currentGrant.body.Term, BaseSequence: base.body.Seq, PreviousSequence: previous.body.Seq, VerifiedGrantReads: len(successors) + 1, VerifiedAnchorReads: reads}, nil
}

func readCandidateGrantSuccession(ctx context.Context, reader candidateObjectReader, pinned *GrantProof, pinnedLoc *CandidateFixtureLocator, successors []CandidateFixtureLocator, limit int) (*GrantProof, *GrantProof, error) {
	raw, err := candidateRecord(ctx, reader, pinnedLoc, CandidateFixtureGrantRecord, limit)
	if err != nil {
		return nil, nil, err
	}
	old, err := CheckGrant(pinned.root, pinned.previous, pinned.ref, raw, limit)
	if err != nil {
		return nil, nil, err
	}
	last := old
	for i := range successors {
		loc := &successors[i]
		raw, err = candidateRecord(ctx, reader, loc, CandidateFixtureGrantRecord, limit)
		if err != nil {
			return nil, nil, err
		}
		last, err = CheckGrant(old.root, last, loc.Owner, raw, limit)
		if err != nil {
			return nil, nil, err
		}
	}
	return old, last, nil
}

func readCandidateNormalHandoverFirst(ctx context.Context, reader candidateObjectReader, grant *GrantProof, loc *CandidateFixtureLocator, directory *CandidateKnownAnchorDirectory, ref nextwire.RecordRef, limit int) (*AnchorProof, error) {
	card, err := reader.Get(ctx, loc, nextwire.ObjectID(grant.body.Authority), limit)
	if err != nil {
		return nil, err
	}
	first, err := readCandidateKnownAnchor(ctx, reader, grant, card, directory, &ref, limit)
	if err != nil {
		return nil, err
	}
	if first.body.Seq != 0 {
		return nil, ErrLink
	}
	if grant.body.Base == nil {
		return nil, ErrHandoverUnsupported
	}
	if first.body.Previous == nil {
		return nil, ErrReference
	}
	return first, nil
}
