package nexttrust

import (
	"bytes"
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CheckCandidateSecondCut verifies the exact retained first and second
// signed projections, both selected full material versions, distinct
// delta Coverage and both chronological history pages in the new root.
// It does not advance a pin or imply retention beyond these roots.
func CheckCandidateSecondCut(ctx context.Context, source candidateFixtureSource, in *CandidateSecondCutInput, cut *CandidateFixtureCut, b CandidateFixtureBudget) (*CandidateSecondCutObservation, error) {
	if source == nil || in == nil || cut == nil {
		return nil, artifact.ErrInvalid
	}
	if b.Material.MaxRequests < 2 {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateSecondCutObservation, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		base, err := candidateOpenSecondBase(ctx, reader, in, b)
		if err != nil {
			return nil, err
		}
		defer base.context.scope.close()
		return candidateCheckSecondProjection(ctx, reader, base, cut, b)
	})
}
func candidateCheckSecondProjection(ctx context.Context, reader candidateObjectReader, base *candidateSecondBase, loc *CandidateFixtureCut, b CandidateFixtureBudget) (*CandidateSecondCutObservation, error) {
	prev := base.context
	s := prev.scope
	cut, err := candidateReadSuccessor(ctx, reader, s, &loc.Anchor, b)
	if err != nil {
		return nil, err
	}
	if cut.body.Seq != 2 || cut.body.Horizon == nil || *cut.body.Horizon != prev.initial.ref ||
		len(cut.body.Keys.Skips) != 2 || cut.body.Keys.Skips[0] != s.trust.anchor.ref || cut.body.Keys.Skips[1] != prev.initial.ref {
		return nil, ErrLink
	}
	checked, err := candidateVerifyProjection(ctx, reader, s, base.core, cut, loc, b)
	if err != nil {
		return nil, err
	}
	if err := candidateCheckSecondHistory(ctx, reader, base, cut, &loc.Snapshot, b); err != nil {
		return nil, err
	}
	updated, err := candidateReadCutMaterial(ctx, prev.material, checked, &loc.Snapshot)
	if err != nil {
		return nil, err
	}
	return &CandidateSecondCutObservation{Anchor: cut.ref, Old: prev.old, Updated: *updated, Covered: base.record.ref.Statement, HistoryPages: 2}, nil
}
func candidateCheckSecondHistory(ctx context.Context, reader candidateObjectReader, base *candidateSecondBase, cut *AnchorProof, loc *CandidateFixtureLocator, b CandidateFixtureBudget) error {
	s := base.context.scope
	raw, err := candidateSecondHistoryPlain(ctx, reader, s, cut, loc, cut.body.History, nextwire.HistoryIndex, b.Payload.MaxBytes, b)
	if err != nil {
		return err
	}
	defer clear(raw)
	var index candidateFirstHistoryIndex
	if err := artifact.DecodeBounded(raw, &index, b.Payload.MaxBytes); err != nil {
		return err
	}
	prev := base.context.firstHistory
	if len(index.Pages) != 2 || index.Pages[0] != prev || index.Pages[1] == prev {
		return ErrCandidateHistoryMismatch
	}
	oldWire, err := reader.Get(ctx, loc, prev, b.MaxPackBytes)
	if err != nil {
		return err
	}
	if !bytes.Equal(oldWire, base.context.firstHistoryWire) {
		return ErrCandidateHistoryMismatch
	}
	limit := min(b.Payload.MaxBytes, 64<<10)
	plain, err := candidateSecondHistoryPlain(ctx, reader, s, cut, loc, index.Pages[1], nextwire.HistoryPage, limit, b)
	if err != nil {
		return err
	}
	defer clear(plain)
	var page candidateFirstHistoryPage
	if err := artifact.DecodeBounded(plain, &page, limit); err != nil {
		return err
	}
	r := base.record
	if page.Under != r.anchor.ref || page.Term != cut.grant.body.Term || page.Seq != cut.body.Seq || page.Previous == nil || *page.Previous != prev ||
		page.AcceptedAt != nil || page.Omitted != 0 || len(page.Groups) != 1 {
		return ErrCandidateHistoryMismatch
	}
	g := &page.Groups[0]
	if g.Commit != r.ref.Statement || g.Author != r.author || g.Origin != nil || g.EditCount != 1 || len(g.Edits) != 1 ||
		g.Edits[0].Artifact != r.changes.Edits[0].Artifact || g.Edits[0].Operation != candidateHistorySet {
		return ErrCandidateHistoryMismatch
	}
	return nil
}
func candidateSecondHistoryPlain(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, cut *AnchorProof, loc *CandidateFixtureLocator, id nextwire.ObjectID, kind nextwire.ContentKind, limit int, b CandidateFixtureBudget) ([]byte, error) {
	pack, err := candidateFetchPack(ctx, reader, loc, cut, id, kind, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	return candidateOpenPack(pack, s.key, limit)
}
