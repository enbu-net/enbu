package nexttrust

import (
	"bytes"
	"context"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// CandidateFixtureCut is an optional single same-term successor observation.
// It tests an exact unchanged-key, unchanged-roster projection with no old
// horizon retirement or deletion plan, not permission to move a pin.
type CandidateFixtureCut struct {
	Anchor, Snapshot, Coverage CandidateFixtureLocator
}

var ErrCandidateCoverageMismatch = errors.New("candidate fixture successor coverage does not equal authenticated replay")

func candidateReadExactSuccessor(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, loc *CandidateFixtureLocator, b CandidateFixtureBudget) (*AnchorProof, error) {
	wire, err := candidateRecord(ctx, reader, loc, CandidateFixtureAnchorControl, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	cut, err := CheckAnchor(scope.trust.grant, loc.Owner, wire, scope.trust.cardWire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	prev := scope.trust.anchor
	relation, err := CheckSameTermPath(prev, []*AnchorProof{cut, prev})
	if err != nil {
		return nil, err
	}
	if relation != DescendsFromPin || prev.body.Seq == ^uint64(0) || cut.body.Seq != prev.body.Seq+1 || cut.body.Previous == nil || *cut.body.Previous != prev.ref {
		return nil, ErrLink
	}
	if cut.body.Deletions != nil {
		return nil, ErrHandoverUnsupported
	}
	return cut, nil
}

func candidateReadSuccessor(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, loc *CandidateFixtureLocator, b CandidateFixtureBudget) (*AnchorProof, error) {
	cut, err := candidateReadExactSuccessor(ctx, reader, scope, loc, b)
	if err != nil {
		return nil, err
	}
	if !candidateUnchangedKeys(scope.trust.anchor, cut) {
		return nil, ErrHandoverUnsupported
	}
	return cut, nil
}

func candidateUnchangedKeys(previous, cut *AnchorProof) bool {
	a, b := &previous.body.Keys, &cut.body.Keys
	return a.Root == b.Root && a.Generation == b.Generation && a.Roster == b.Roster && a.Seats == b.Seats && a.Tree == b.Tree && a.Paths == b.Paths && len(a.Recovery) == 0 && len(b.Recovery) == 0
}

func candidateCutCoverage(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, cut *AnchorProof, loc *CandidateFixtureLocator, b CandidateFixtureBudget) (*nextwire.CoverageDelta, error) {
	if err := candidateOwner(loc, cut.ref, CandidateFixtureCoverageRoot); err != nil {
		return nil, err
	}
	pack, err := candidateFetchPack(ctx, reader, loc, cut, cut.body.Coverage, nextwire.Coverage, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	plain, err := candidateOpenPack(pack, scope.key, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	return nextwire.DecodeCoverageDelta(plain, b.Payload)
}

type candidateVerifiedCut struct {
	anchor   *AnchorProof
	snapshot *candidateAuthenticatedSnapshot
	delta    *nextwire.CoverageDelta
}

func candidateCheckCut(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, core *replayCoreResult, loc *CandidateFixtureCut, b CandidateFixtureBudget) (*AnchorProof, error) {
	cut, err := candidateReadSuccessor(ctx, reader, scope, &loc.Anchor, b)
	if err != nil {
		return nil, err
	}
	if cut.body.Seq != 1 || cut.body.Horizon == nil || *cut.body.Horizon != scope.trust.anchor.ref {
		return nil, ErrHandoverUnsupported
	}
	verified, err := candidateVerifyProjection(ctx, reader, scope, core, cut, loc, b)
	if err != nil {
		return nil, err
	}
	return verified.anchor, nil
}
func candidateVerifyProjection(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, core *replayCoreResult, cut *AnchorProof, loc *CandidateFixtureCut, b CandidateFixtureBudget) (*candidateVerifiedCut, error) {
	delta, err := candidateCutCoverage(ctx, reader, scope, cut, &loc.Coverage, b)
	if err != nil {
		return nil, err
	}
	if len(delta.Handles) != 0 {
		return nil, ErrHandoverUnsupported
	}
	if !slices.Equal(core.applied, delta.Covered) {
		return nil, ErrCandidateCoverageMismatch
	}
	snapshot, err := candidateSnapshot(ctx, reader, scope, cut, &loc.Snapshot, b)
	if err != nil {
		return nil, err
	}
	// Equality of the full canonical plaintext is stronger than comparing
	// only the HMAC audit projection. It permits no unverified tombstone
	// drop, author change, or merge-base transformation in this fixture.
	expected, err := nextwire.EncodeSnapshot(core.live, b.Payload)
	if err != nil {
		return nil, err
	}
	defer clear(expected)
	got, err := nextwire.EncodeSnapshot(snapshot.candidates, b.Payload)
	if err != nil {
		return nil, err
	}
	defer clear(got)
	if !bytes.Equal(expected, got) {
		return nil, ErrSnapshotAuditMismatch
	}
	return &candidateVerifiedCut{anchor: cut, snapshot: snapshot, delta: delta}, nil
}
