package nexttrust

import (
	"bytes"
	"context"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CandidateFixtureHandoverInput is one narrow normal handover between
// trusted authorities under the same threshold-checked genesis Root,
// with one checked old cut and independent new Snapshot/coverage roots.
type CandidateFixtureHandoverInput struct {
	Initial                    CandidateFixtureInput
	InitialCoverage, OldCommit CandidateFixtureLocator
	OldCut                     CandidateFixtureCut
	NewAuthority               nextwire.DeviceID
	NewIdentity                *agefile.HybridIdentity
	Grant                      CandidateFixtureLocator
	First                      CandidateFixtureCut
	CoverageCarry              CandidateFixtureLocator
}
type CandidateFixtureHandoverObservation struct {
	OldTerm, NewTerm, OldGeneration, NewGeneration uint64
	OldAnchor, NewAnchor, NewGrant                 nextwire.RecordRef
	CoveragePacksCarried                           int
	OldMaterial, NewMaterial                       CandidateFixtureMaterialObservation
	NewAuthorityWasReader, OldGrantSuperseded      bool
}
type candidateHandoverBase struct {
	scope   *candidateAuthenticatedScope
	checked *candidateVerifiedCut
}

func RunCandidateFixtureHandover(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureHandoverInput, b CandidateFixtureBudget) (*CandidateFixtureHandoverObservation, error) {
	return secretmem.Run(func() (*CandidateFixtureHandoverObservation, error) {
		return runCandidateFixtureHandover(ctx, source, in, b)
	})
}
func runCandidateFixtureHandover(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureHandoverInput, b CandidateFixtureBudget) (*CandidateFixtureHandoverObservation, error) {
	if source == nil || in == nil || in.NewIdentity == nil || in.Initial.Identity == nil || in.NewAuthority == in.Initial.Device || len(in.Initial.Commits) != 0 || in.Initial.Cut != nil || len(in.Initial.MaterialReads) != 0 || b.Replay.MaxCommits < 1 {
		return nil, artifact.ErrInvalid
	}
	reader, err := source.candidateOperation()
	if err != nil {
		return nil, err
	}
	old, err := candidateOpenHandoverBase(ctx, reader, in, in.Initial.Device, in.Initial.Identity, b)
	if err != nil {
		return nil, err
	}
	defer old.scope.close()
	newBase, err := candidateOpenHandoverBase(ctx, reader, in, in.NewAuthority, in.NewIdentity, b)
	if err != nil {
		return nil, err
	}
	defer newBase.scope.close()
	if old.scope.trust.grant.body.Authority != in.Initial.Device || !bytes.Equal(old.scope.key, newBase.scope.key) || old.scope.rootFingerprint != newBase.scope.rootFingerprint || old.checked.anchor.ref != newBase.checked.anchor.ref {
		return nil, ErrCandidateMembershipTransition
	}
	return candidateHandoverFirst(ctx, reader, newBase, in, b)
}
func candidateOpenHandoverBase(ctx context.Context, reader candidateObjectReader, in *CandidateFixtureHandoverInput, device nextwire.DeviceID, identity *agefile.HybridIdentity, b CandidateFixtureBudget) (*candidateHandoverBase, error) {
	initial := in.Initial
	initial.Device, initial.Identity = device, identity
	trust, err := checkCandidateInitialTrust(ctx, reader, &initial, b)
	if err != nil {
		return nil, err
	}
	scope, err := candidateOpenScope(ctx, reader, trust, identity, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			scope.close()
		}
	}()
	snapshot, err := candidateSnapshot(ctx, reader, scope, trust.anchor, &initial.Snapshot, b)
	if err != nil {
		return nil, err
	}
	if len(snapshot.candidates) != 0 {
		return nil, ErrHandoverUnsupported
	}
	commits, err := candidateCommitRecords(ctx, reader, scope, []CandidateFixtureLocator{in.OldCommit}, b)
	if err != nil {
		return nil, err
	}
	core, err := replayEpochCore(trust.anchor, snapshot.candidates, commits, b.Replay)
	if err != nil {
		return nil, err
	}
	cut, err := candidateReadSuccessor(ctx, reader, scope, &in.OldCut.Anchor, b)
	if err != nil {
		return nil, err
	}
	if cut.body.Horizon == nil || *cut.body.Horizon != trust.anchor.ref || len(core.live) != 1 {
		return nil, ErrHandoverUnsupported
	}
	checked, err := candidateVerifyProjection(ctx, reader, scope, core, cut, &in.OldCut, b)
	if err != nil {
		return nil, err
	}
	keep = true
	return &candidateHandoverBase{scope: scope, checked: checked}, nil
}
func candidateHandoverFirst(ctx context.Context, reader candidateObjectReader, base *candidateHandoverBase, in *CandidateFixtureHandoverInput, b CandidateFixtureBudget) (*CandidateFixtureHandoverObservation, error) {
	grant, card, wire, err := candidateHandoverGrant(ctx, reader, base, in, b)
	if err != nil {
		return nil, err
	}
	anchor, err := candidateHandoverAnchor(ctx, reader, base, grant, wire, in, b)
	if err != nil {
		return nil, err
	}
	trust := candidateTransitionTrust(base.scope.trust, anchor, &in.First.Anchor, in.NewAuthority)
	trust.grant, trust.card, trust.cardWire = grant, card, wire
	scope, err := candidateOpenTransitionScope(ctx, reader, trust, in.NewIdentity, b)
	if err != nil {
		return nil, err
	}
	defer scope.close()
	if err := candidateHandoverSameRoster(base.scope, scope); err != nil {
		return nil, err
	}
	if err := candidateHandoverCoverageCarry(ctx, reader, base, anchor, in, b); err != nil {
		return nil, err
	}
	// The new term's first cut covers no additional Commits: the actual
	// previously checked Snapshot must remain the full projection.
	core := &replayCoreResult{anchor: base.checked.anchor, live: base.checked.snapshot.candidates, applied: []nextwire.StatementID{}}
	result, err := candidateVerifyProjection(ctx, reader, scope, core, anchor, &in.First, b)
	if err != nil {
		return nil, err
	}
	if len(result.snapshot.candidates) != 1 {
		return nil, ErrHandoverUnsupported
	}
	remaining := b.Material
	oldMaterial, err := candidateTransitionMaterial(ctx, reader, &base.checked.snapshot.candidates[0], base.checked.anchor, &in.OldCut.Snapshot, &remaining)
	if err != nil {
		return nil, err
	}
	newMaterial, err := candidateTransitionMaterial(ctx, reader, &result.snapshot.candidates[0], anchor, &in.First.Snapshot, &remaining)
	if err != nil {
		return nil, err
	}
	if oldMaterial.Digest != newMaterial.Digest || oldMaterial.VerifiedBytes != newMaterial.VerifiedBytes {
		return nil, ErrCandidateMaterialDigest
	}
	return &CandidateFixtureHandoverObservation{OldTerm: base.scope.trust.grant.body.Term, NewTerm: grant.body.Term, OldGeneration: base.scope.trust.anchor.body.Keys.Generation, NewGeneration: anchor.body.Keys.Generation, OldAnchor: base.checked.anchor.ref, NewAnchor: anchor.ref, NewGrant: grant.ref, CoveragePacksCarried: 2, OldMaterial: *oldMaterial, NewMaterial: *newMaterial, NewAuthorityWasReader: true, OldGrantSuperseded: true}, nil
}
func candidateHandoverSameRoster(old, newScope *candidateAuthenticatedScope) error {
	if !sameContinuingPerson(old, newScope) || len(old.roster) != len(newScope.roster) || bytes.Equal(old.key, newScope.key) || old.rootFingerprint == newScope.rootFingerprint {
		return ErrCandidateMembershipTransition
	}
	for i := range old.roster {
		a, z := &old.roster[i], &newScope.roster[i]
		if a.First != z.First || a.Page != z.Page {
			return ErrCandidateMembershipTransition
		}
	}
	// Same authenticated pages; wrap their existing page keys under the
	// optional whole-tree refreshed scope generation.
	return candidateCheckPageKeys(old, newScope, -1)
}
func candidateCoverageEqual(a, z *nextwire.CoverageDelta) bool {
	return slices.Equal(a.Covered, z.Covered) && slices.Equal(a.Handles, z.Handles)
}
