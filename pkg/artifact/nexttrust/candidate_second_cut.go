package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateSecondCutContext supplies exact retained genesis, first
// creation and actually signed first Cut. No stored pin or caller-
// asserted snapshot/observed version is an authorization proof.
type CandidateSecondCutContext struct {
	First    CandidateFirstCutInput
	Previous CandidateFixtureCut
}
type CandidateSecondCutInput struct {
	Context CandidateSecondCutContext
	Update  CandidateFixtureLocator
}
type CandidateUpdateInput struct {
	Expected nextwire.VersionID
	Value    CandidateCreationInput
}
type CandidateSecondCutPlan struct {
	Cut     CandidateFixtureCut
	Bundles []CandidateFixtureBundle
}
type CandidateSecondCutObservation struct {
	Anchor       nextwire.RecordRef
	Old, Updated CandidateFixtureMaterialObservation
	Covered      nextwire.StatementID
	HistoryPages int
}
type candidateSecondContext struct {
	scope            *candidateAuthenticatedScope
	initial          *AnchorProof
	first            *candidateVerifiedCut
	old              CandidateFixtureMaterialObservation
	firstHistory     nextwire.ObjectID
	firstHistoryWire []byte
	material         *candidateMaterialContext
}
type candidateSecondBase struct {
	context *candidateSecondContext
	record  *replayRecord
	core    *replayCoreResult
}

func candidateOpenSecondContext(ctx context.Context, reader candidateObjectReader, in *CandidateSecondCutContext, b CandidateFixtureBudget) (*candidateSecondContext, error) {
	if in == nil || b.Material.MaxRequests < 1 {
		return nil, nextwire.ErrPayloadBudget
	}
	base, err := candidateOpenFirstCutBase(ctx, reader, &in.First, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			base.scope.close()
		}
	}()
	initial := base.scope.trust.anchor
	cut, err := candidateReadSuccessor(ctx, reader, base.scope, &in.Previous.Anchor, b)
	if err != nil {
		return nil, err
	}
	if cut.body.Seq != 1 || cut.body.Horizon == nil || *cut.body.Horizon != initial.ref {
		return nil, ErrLink
	}
	first, err := candidateVerifyProjection(ctx, reader, base.scope, base.core, cut, &in.Previous, b)
	if err != nil {
		return nil, err
	}
	if err := candidateCheckFirstHistory(ctx, reader, base, cut, &in.Previous.Snapshot, b); err != nil {
		return nil, err
	}
	page, wire, err := candidateReadFirstHistoryCarry(ctx, reader, base, cut, &in.Previous.Snapshot, b)
	if err != nil {
		return nil, err
	}
	material := &candidateMaterialContext{reader: reader, budget: b.Material}
	old, err := candidateReadCutMaterial(ctx, material, first, &in.Previous.Snapshot)
	if err != nil {
		return nil, err
	}
	base.scope.trust.anchor = cut
	keep = true
	return &candidateSecondContext{scope: base.scope, initial: initial, first: first, old: *old, firstHistory: page, firstHistoryWire: wire, material: material}, nil
}
func candidateReadCutMaterial(ctx context.Context, m *candidateMaterialContext, cut *candidateVerifiedCut, loc *CandidateFixtureLocator) (*CandidateFixtureMaterialObservation, error) {
	if len(cut.snapshot.candidates) != 1 || m.budget.MaxRequests < 1 {
		return nil, nextwire.ErrPayloadBudget
	}
	m.budget.MaxRequests--
	v := &cut.snapshot.candidates[0]
	if v.Value == nil {
		return nil, ErrCandidateMaterialUnavailable
	}
	src := &candidateMaterialSource{value: v.Value, anchor: cut.anchor, locator: loc}
	req := &CandidateFixtureMaterialRequest{Version: v.Version, Mode: CandidateMaterialFull, Source: CandidateMaterialSuccessorRoot}
	return m.readSelected(ctx, req, src)
}
func candidateReadFirstHistoryCarry(ctx context.Context, reader candidateObjectReader, base *candidateFirstCutBase, cut *AnchorProof, loc *CandidateFixtureLocator, b CandidateFixtureBudget) (nextwire.ObjectID, []byte, error) {
	raw, err := candidateFirstHistoryPlain(ctx, reader, base, cut, loc, cut.body.History, nextwire.HistoryIndex, b.Payload.MaxBytes, b)
	if err != nil {
		return nextwire.ObjectID{}, nil, err
	}
	defer clear(raw)
	var index candidateFirstHistoryIndex
	if err := artifact.DecodeBounded(raw, &index, b.Payload.MaxBytes); err != nil {
		return nextwire.ObjectID{}, nil, err
	}
	if len(index.Pages) != 1 {
		return nextwire.ObjectID{}, nil, ErrCandidateHistoryMismatch
	}
	wire, err := reader.Get(ctx, loc, index.Pages[0], b.MaxPackBytes)
	if err != nil {
		return nextwire.ObjectID{}, nil, err
	}
	return index.Pages[0], wire, nil
}

// PrepareCandidateSecondUpdate is a narrow exact compare-version single
// artifact update after a verified first Cut. Replays of arbitrary old
// snapshots, multi-writer merging, or cross-term key transitions remain
// outside this isolated authoring slice.
func PrepareCandidateSecondUpdate(ctx context.Context, source *CandidateFixtureReader, in *CandidateSecondCutContext, signer signing.Signer, req *CandidateUpdateInput, b CandidateCreationBudget) (*CandidateCreationPlan, error) {
	if source == nil || in == nil || signer == nil || req == nil {
		return nil, artifact.ErrInvalid
	}
	if b.MaxMaterialBytes < 0 || len(req.Value.Data) > b.MaxMaterialBytes || b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxPlanBytes <= 0 || len(req.Value.Data) > b.MaxPlanBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateCreationPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		second, err := candidateOpenSecondContext(ctx, reader, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer second.scope.close()
		t := second.scope.trust
		role := second.scope.roles[t.device]
		if role == nil || !slices.Contains(role.person.Rights, nextwire.WriteRight) || !signer.Public().Equal(role.card.Key) {
			return nil, artifact.ErrAuthority
		}
		if req.Expected != second.old.Version {
			return nil, ErrReference
		}
		return candidateAuthorSingleEdit(ctx, second.scope, role.card, signer, &req.Value, b, req.Expected.Artifact, nil, []nextwire.VersionID{req.Expected})
	})
}
func candidateOpenSecondBase(ctx context.Context, reader candidateObjectReader, in *CandidateSecondCutInput, b CandidateFixtureBudget) (*candidateSecondBase, error) {
	previous, err := candidateOpenSecondContext(ctx, reader, &in.Context, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			previous.scope.close()
		}
	}()
	update, err := candidateCommit(ctx, reader, previous.scope, &in.Update, b)
	if err != nil {
		return nil, err
	}
	r := &update.record
	if len(r.changes.Edits) != 1 {
		return nil, ErrHandoverUnsupported
	}
	edit := &r.changes.Edits[0]
	if r.changes.Origin != nil || edit.Create != nil || edit.Value == nil || edit.Artifact != previous.old.Version.Artifact ||
		len(edit.Observed) != 1 || edit.Observed[0] != previous.old.Version || edit.Base != nil {
		return nil, ErrCandidateCoverageMismatch
	}
	core, err := replayEpochCore(previous.scope.trust.anchor, previous.first.snapshot.candidates, []*replayRecord{r}, b.Replay)
	if err != nil {
		return nil, err
	}
	if len(core.applied) != 1 || core.applied[0] != r.ref.Statement || len(core.live) != 1 ||
		core.live[0].Version != (nextwire.VersionID{Artifact: edit.Artifact, Commit: r.ref.Statement}) || core.live[0].Value == nil {
		return nil, ErrCandidateCoverageMismatch
	}
	keep = true
	return &candidateSecondBase{context: previous, record: r, core: core}, nil
}
