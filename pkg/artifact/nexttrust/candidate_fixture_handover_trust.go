package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateHandoverGrant(ctx context.Context, reader candidateObjectReader, base *candidateHandoverBase, in *CandidateFixtureHandoverInput, b CandidateFixtureBudget) (*GrantProof, *nextwire.DeviceCard, []byte, error) {
	old := base.scope.trust.grant
	wire, err := candidateRecord(ctx, reader, &in.Grant, CandidateFixtureGrantRecord, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	g, err := CheckGrant(old.root, old, in.Grant.Owner, wire, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	if g.body.Authority != in.NewAuthority || g.body.Base == nil || g.recoveryOnly {
		return nil, nil, nil, ErrHandoverUnsupported
	}
	carry, err := CheckCarry(nil, old.root, nil)
	if err != nil {
		return nil, nil, nil, err
	}
	newStatus, err := CheckActivation(carry, g, []*GrantProof{old})
	if err != nil {
		return nil, nil, nil, err
	}
	oldStatus, err := CheckActivation(carry, old, []*GrantProof{g})
	if err != nil {
		return nil, nil, nil, err
	}
	if newStatus.State() != EligibleGrant || oldStatus.State() != HistoricalGrant {
		return nil, nil, nil, artifact.ErrAuthority
	}
	cardWire, err := reader.Get(ctx, &in.Grant, nextwire.ObjectID(g.body.Authority), b.MaxRecordBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	card, id, err := nextwire.DecodeDeviceCard(cardWire, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	if id != g.body.Authority || id != base.scope.trust.device {
		return nil, nil, nil, ErrReference
	}
	return g, card, cardWire, nil
}
func candidateHandoverAnchor(ctx context.Context, reader candidateObjectReader, base *candidateHandoverBase, g *GrantProof, cardWire []byte, in *CandidateFixtureHandoverInput, b CandidateFixtureBudget) (*AnchorProof, error) {
	wire, err := candidateRecord(ctx, reader, &in.First.Anchor, CandidateFixtureAnchorControl, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	first, err := CheckAnchor(g, in.First.Anchor.Owner, wire, cardWire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	oldInitial, oldCut := base.scope.trust.anchor, base.checked.anchor
	basePath, previousPath := []*AnchorProof{oldCut}, []*AnchorProof{oldCut}
	if *g.body.Base == oldInitial.ref {
		basePath = []*AnchorProof{oldInitial}
		previousPath = []*AnchorProof{oldCut, oldInitial}
	}
	relation, err := CheckNormalHandover(oldCut, first, basePath, previousPath)
	if err != nil {
		return nil, err
	}
	if relation != NormalHandoverLink {
		return nil, ErrHandoverUnsupported
	}
	if first.body.Horizon == nil || oldCut.body.Horizon == nil || *first.body.Horizon != *oldCut.body.Horizon || first.body.Deletions != nil {
		return nil, ErrHandoverUnsupported
	}
	a, z := &oldCut.body.Keys, &first.body.Keys
	// This narrow candidate uses the explicitly permitted optional
	// whole-tree refresh by the new trusted Authority; no assertion
	// that unchanged old-Authority trees are universally invalid.
	if a.Root != z.Root || a.Generation == ^uint64(0) || z.Generation != a.Generation+1 || len(z.Recovery) != 0 || a.Tree == z.Tree || a.Seats != z.Seats {
		return nil, ErrHandoverUnsupported
	}
	return first, nil
}
func candidateHandoverCoverageCarry(ctx context.Context, reader candidateObjectReader, base *candidateHandoverBase, first *AnchorProof, in *CandidateFixtureHandoverInput, b CandidateFixtureBudget) error {
	if err := candidateOwner(&in.CoverageCarry, first.ref, CandidateFixtureCoverageCarry); err != nil {
		return err
	}
	initial := base.scope.trust.anchor
	initialCoverage, err := candidateCutCoverage(ctx, reader, base.scope, initial, &in.InitialCoverage, b)
	if err != nil {
		return err
	}
	for i, a := range []*AnchorProof{initial, base.checked.anchor} {
		expected := initialCoverage
		if i == 1 {
			expected = base.checked.delta
		}
		pack, err := candidateFetchPack(ctx, reader, &in.CoverageCarry, a, a.body.Coverage, nextwire.Coverage, b.MaxPackBytes)
		if err != nil {
			return err
		}
		plain, err := candidateOpenPack(pack, base.scope.key, b.Payload.MaxBytes)
		if err != nil {
			return err
		}
		actual, err := nextwire.DecodeCoverageDelta(plain, b.Payload)
		clear(plain)
		if err != nil {
			return err
		}
		if !candidateCoverageEqual(expected, actual) {
			return ErrCandidateCoverageMismatch
		}
	}
	return nil
}
