package nexttrust

import (
	"context"
	"math"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

type candidateAuthoredRekeyProjection struct {
	core   *replayCoreResult
	state  *candidateMembershipRekeyState
	chunks [][]byte
	keys   [][]byte
	budget CandidateFirstCutBudget
}

func (p *candidateAuthoredRekeyProjection) close() {
	for _, key := range p.keys {
		clear(key)
	}
}
func candidateAuthorMembershipRekeyStep(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, change *CandidateMembershipChange, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateMembershipAuthorPlan, error) {
	s := old.scope
	prev := s.trust.anchor
	if prev.body.Seq >= CandidateBoundedHistoryLimit || prev.body.Horizon == nil {
		return nil, ErrHandoverUnsupported
	}
	core, records, err := candidateMembershipRekeyReplay(ctx, reader, old, change, b.Fixture)
	if err != nil {
		return nil, err
	}
	projection, err := candidatePrepareMembershipRekeyMaterial(ctx, reader, old, core, records, change, b)
	if err != nil {
		return nil, err
	}
	defer projection.close()
	keys := prev.body.Keys
	keys.Skips = candidateExpectedSkips(old.anchors, prev.body.Seq+1)
	cut := &nextwire.Anchor{Workspace: prev.body.Workspace, Scope: prev.body.Scope, Grant: prev.grant.ref, Seq: prev.body.Seq + 1, Previous: &prev.ref, Horizon: prev.body.Horizon, Keys: keys}
	snap, cov, err := candidateAuthorProjectionWithKey(projection.core, cut, s.key, b.Fixture)
	if err != nil {
		return nil, err
	}
	history, err := candidateAuthorMembershipHistory(ctx, reader, old, records, cut, s.key, b.Fixture)
	if err != nil {
		return nil, err
	}
	snapshot := make([][]byte, 0, 1+len(history)+len(projection.chunks))
	snapshot = append(snapshot, snap)
	snapshot = append(snapshot, history...)
	snapshot = append(snapshot, projection.chunks...)
	control, err := candidateCopyRekeyMembershipControl(ctx, reader, old, b.Fixture)
	if err != nil {
		return nil, err
	}
	plan, err := candidateSealGenericMembership(ctx, s, cut, control, snapshot, cov, signer, b)
	if err != nil {
		return nil, err
	}
	return &CandidateMembershipAuthorPlan{Cut: plan.Cut, Bundles: plan.Bundles, Mode: change.Mode, Generation: cut.Keys.Generation, RekeyPending: projection.state.pending()}, nil
}
func candidatePrepareMembershipRekeyMaterial(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, core *replayCoreResult, records []*replayRecord, change *CandidateMembershipChange, b CandidateFirstCutBudget) (*candidateAuthoredRekeyProjection, error) {
	p := &candidateAuthoredRekeyProjection{core: core, state: old.rekey.clone(), budget: b}
	keep := false
	defer func() {
		if !keep {
			p.close()
		}
	}()
	selected := make(map[nextwire.VersionID]bool, len(change.RekeyVersions))
	for _, id := range change.RekeyVersions {
		if err := p.rekeyOne(ctx, reader, old, id); err != nil {
			return nil, err
		}
		selected[id] = true
	}
	unaffected := *core
	unaffected.live = slices.DeleteFunc(slices.Clone(core.live), func(v nextwire.SnapshotCandidate) bool { return selected[v.Version] })
	chunks, err := candidateAuthorMembershipMaterial(ctx, reader, old, &unaffected, records, change, p.budget)
	if err != nil {
		return nil, err
	}
	p.chunks = append(p.chunks, chunks...)
	keep = true
	return p, nil
}
func (p *candidateAuthoredRekeyProjection) rekeyOne(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, id nextwire.VersionID) error {
	selected := candidateFindVersion(p.core.live, id)
	if selected == nil || selected.Value == nil || selected.Value.Material.Blob == nil || selected.Previous != nil {
		return ErrCandidateMembershipTransition
	}
	src := &candidateMaterialSource{value: selected.Value, anchor: old.scope.trust.anchor, locator: &old.snapshotRoot}
	rekey, chunks, err := candidateAuthorRekeyMaterial(ctx, reader, src, p.budget)
	if err != nil {
		return err
	}
	p.keys = append(p.keys, rekey.DEK)
	before := selected.Value.Material.Blob
	if err = p.state.replace(id, before, rekey); err != nil {
		return err
	}
	projection, err := candidateReplaceMaterial(p.core, id, rekey)
	if err != nil {
		return err
	}
	if before.Size > uint64(math.MaxInt) {
		return nextwire.ErrPayloadBudget
	}
	p.budget.MaxMaterialBytes -= int(before.Size)
	p.budget.MaxChunks -= len(before.Chunks)
	for _, raw := range chunks {
		if len(raw) > p.budget.MaxPlanBytes {
			return nextwire.ErrPayloadBudget
		}
		p.budget.MaxPlanBytes -= len(raw)
	}
	p.core = projection
	p.chunks = append(p.chunks, chunks...)
	return nil
}
func candidateCopyRekeyMembershipControl(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, b CandidateFixtureBudget) ([][]byte, error) {
	s := old.scope
	t := s.trust
	a := t.anchor
	cards, err := candidateAuthorMembershipCards(ctx, reader, s, &candidateMembershipAuthorChange{people: old.layout.people}, b)
	if err != nil {
		return nil, err
	}
	control, err := candidateCopyMembershipControl(ctx, reader, s, old.layout, b)
	if err != nil {
		return nil, err
	}
	cards = append(cards, control...)
	for _, id := range []nextwire.ObjectID{a.body.Keys.Roster, s.roster[0].Page} {
		wire, err := reader.Get(ctx, &t.anchorRoot, id, b.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		cards = append(cards, wire)
	}
	return cards, nil
}
