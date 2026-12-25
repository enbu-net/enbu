package nexttrust

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CheckCandidateFirstCut verifies actual signed same-term successor,
// exact replay projection/Coverage, explicit chronological history
// page and full selected material in its independently owned root.
func CheckCandidateFirstCut(ctx context.Context, source candidateFixtureSource, in *CandidateFirstCutInput, cut *CandidateFixtureCut, b CandidateFixtureBudget) (*CandidateFirstCutObservation, error) {
	if source == nil || in == nil || cut == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateFirstCutObservation, error) { return checkCandidateFirstCut(ctx, source, in, cut, b) })
}
func checkCandidateFirstCut(ctx context.Context, source candidateFixtureSource, in *CandidateFirstCutInput, loc *CandidateFixtureCut, b CandidateFixtureBudget) (*CandidateFirstCutObservation, error) {
	reader, err := source.candidateOperation()
	if err != nil {
		return nil, err
	}
	base, err := candidateOpenFirstCutBase(ctx, reader, in, b)
	if err != nil {
		return nil, err
	}
	defer base.scope.close()
	cut, err := candidateReadSuccessor(ctx, reader, base.scope, &loc.Anchor, b)
	if err != nil {
		return nil, err
	}
	if cut.body.Horizon == nil || *cut.body.Horizon != base.scope.trust.anchor.ref {
		return nil, ErrLink
	}
	checked, err := candidateVerifyProjection(ctx, reader, base.scope, base.core, cut, loc, b)
	if err != nil {
		return nil, err
	}
	if err := candidateCheckFirstHistory(ctx, reader, base, cut, &loc.Snapshot, b); err != nil {
		return nil, err
	}
	if b.Material.MaxRequests < 1 {
		return nil, nextwire.ErrPayloadBudget
	}
	v := &checked.snapshot.candidates[0]
	src := &candidateMaterialSource{value: v.Value, anchor: cut, locator: &loc.Snapshot}
	req := &CandidateFixtureMaterialRequest{Version: v.Version, Mode: CandidateMaterialFull, Source: CandidateMaterialSuccessorRoot}
	material := candidateMaterialContext{reader: reader, budget: b.Material}
	got, err := material.readSelected(ctx, req, src)
	if err != nil {
		return nil, err
	}
	return &CandidateFirstCutObservation{Anchor: cut.ref, Version: v.Version, CoverageCount: len(checked.delta.Covered), HistoryGroups: 1, Material: *got}, nil
}

// ErrCandidateHistoryMismatch is a display-history audit failure,
// distinct from data Coverage/replay and missing storage.
var ErrCandidateHistoryMismatch = errors.New("candidate first cut history does not match authenticated accepted edits")

const candidateHistorySet = "set"

type candidateFirstHistoryIndex struct {
	_     struct{} `cbor:",toarray"`
	Pages []nextwire.ObjectID
}
type candidateFirstHistoryPage struct {
	_          struct{} `cbor:",toarray"`
	Under      nextwire.RecordRef
	Term, Seq  uint64
	Previous   *nextwire.ObjectID
	AcceptedAt *uint64
	Omitted    uint64
	Groups     []candidateFirstHistoryGroup
}
type candidateFirstHistoryGroup struct {
	_         struct{} `cbor:",toarray"`
	Commit    nextwire.StatementID
	Author    nextwire.DeviceID
	Origin    *candidateFirstHistoryOrigin
	EditCount uint64
	Edits     []candidateFirstHistoryEdit
}
type candidateFirstHistoryOrigin struct {
	_        struct{} `cbor:",toarray"`
	Source   nextwire.StatementID
	Reviewed bool
}
type candidateFirstHistoryEdit struct {
	_         struct{} `cbor:",toarray"`
	Artifact  nextwire.ArtifactID
	Operation string
}

func candidateCheckFirstHistory(ctx context.Context, reader candidateObjectReader, base *candidateFirstCutBase, cut *AnchorProof, loc *CandidateFixtureLocator, b CandidateFixtureBudget) error {
	raw, err := candidateFirstHistoryPlain(ctx, reader, base, cut, loc, cut.body.History, nextwire.HistoryIndex, b.Payload.MaxBytes, b)
	if err != nil {
		return err
	}
	defer clear(raw)
	var index candidateFirstHistoryIndex
	if err = artifact.DecodeBounded(raw, &index, b.Payload.MaxBytes); err != nil {
		return err
	}
	if len(index.Pages) != 1 {
		return ErrCandidateHistoryMismatch
	}
	limit := min(b.Payload.MaxBytes, 64<<10)
	rawPage, err := candidateFirstHistoryPlain(ctx, reader, base, cut, loc, index.Pages[0], nextwire.HistoryPage, limit, b)
	if err != nil {
		return err
	}
	defer clear(rawPage)
	var page candidateFirstHistoryPage
	if err := artifact.DecodeBounded(rawPage, &page, limit); err != nil {
		return err
	}
	r := base.record
	if page.Under != r.anchor.ref || page.Term != cut.grant.body.Term || page.Seq != cut.body.Seq || page.Previous != nil || page.AcceptedAt != nil || page.Omitted != 0 || len(page.Groups) != 1 {
		return ErrCandidateHistoryMismatch
	}
	g := &page.Groups[0]
	if g.Commit != r.ref.Statement || g.Author != r.author || g.Origin != nil || g.EditCount != 1 || len(g.Edits) != 1 || g.Edits[0].Artifact != r.changes.Edits[0].Artifact || g.Edits[0].Operation != candidateHistorySet {
		return ErrCandidateHistoryMismatch
	}
	return nil
}
func candidateFirstHistoryPlain(ctx context.Context, reader candidateObjectReader, base *candidateFirstCutBase, cut *AnchorProof, loc *CandidateFixtureLocator, id nextwire.ObjectID, kind nextwire.ContentKind, limit int, b CandidateFixtureBudget) ([]byte, error) {
	pack, err := candidateFetchPack(ctx, reader, loc, cut, id, kind, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	// This accepted predecessor is the history audience. Current
	// and old keys coincide only in the narrow unchanged-key cut.
	return candidateOpenPack(pack, base.scope.key, limit)
}
