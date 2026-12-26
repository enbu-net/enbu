package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CandidateGenesisObservation is a verified empty single-owner candidate
// genesis, not a published workspace, accepted durable pin or production
// format approval.
type CandidateGenesisObservation struct {
	Workspace                                  nextwire.WorkspaceID
	Scope                                      nextwire.ScopeID
	Device                                     nextwire.DeviceID
	Genesis                                    nextwire.RecordRef
	Anchor                                     nextwire.RecordRef
	EmptySnapshot, EmptyHistory, EmptyCoverage bool
}

// CheckCandidateGenesis verifies all required empty-genesis owned roots,
// including History and Coverage, independently of a candidate author.
func CheckCandidateGenesis(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureInput, coverage *CandidateFixtureLocator, b CandidateFixtureBudget) (*CandidateGenesisObservation, error) {
	return secretmem.Run(func() (*CandidateGenesisObservation, error) {
		return checkCandidateGenesis(ctx, source, in, coverage, b)
	})
}
func checkCandidateGenesis(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureInput, coverage *CandidateFixtureLocator, b CandidateFixtureBudget) (*CandidateGenesisObservation, error) {
	if source == nil || in == nil || coverage == nil || (in.PathMode != CandidateFixtureDirectPath && in.PathMode != CandidateFixturePositionalIndexedPath) || len(in.Commits) != 0 || in.Cut != nil || len(in.MaterialReads) != 0 {
		return nil, artifact.ErrInvalid
	}
	reader, err := source.candidateOperation()
	if err != nil {
		return nil, err
	}
	t, err := checkCandidateInitialTrust(ctx, reader, in, b)
	if err != nil {
		return nil, err
	}
	if err := candidateGenesisSingleOwner(ctx, reader, t, &in.Root, b); err != nil {
		return nil, err
	}
	scope, err := candidateOpenScope(ctx, reader, t, in.Identity, b)
	if err != nil {
		return nil, err
	}
	defer scope.close()
	if err := candidateGenesisMembership(ctx, reader, scope, b); err != nil {
		return nil, err
	}
	snapshot, err := candidateSnapshot(ctx, reader, scope, t.anchor, &in.Snapshot, b)
	if err != nil {
		return nil, err
	}
	if len(snapshot.candidates) != 0 {
		return nil, ErrSnapshotAuditMismatch
	}
	if err := candidateGenesisHistory(ctx, reader, scope, &in.Snapshot, b); err != nil {
		return nil, err
	}
	delta, err := candidateCutCoverage(ctx, reader, scope, t.anchor, coverage, b)
	if err != nil {
		return nil, err
	}
	if len(delta.Covered) != 0 || len(delta.Handles) != 0 {
		return nil, ErrCandidateCoverageMismatch
	}
	return &CandidateGenesisObservation{Workspace: t.anchor.body.Workspace, Scope: t.anchor.body.Scope, Device: t.device, Genesis: in.Genesis, Anchor: t.anchor.ref, EmptySnapshot: true, EmptyHistory: true, EmptyCoverage: true}, nil
}
func candidateGenesisSingleOwner(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, loc *CandidateFixtureLocator, b CandidateFixtureBudget) error {
	root := t.grant.root
	if root.number != 0 || root.threshold != 1 || len(root.signers) != 1 || t.device != t.grant.body.Authority || t.grant.body.Term != 1 || t.anchor.body.Keys.Generation != 1 || t.anchor.body.Horizon != nil || t.anchor.body.Deletions != nil {
		return ErrHandoverUnsupported
	}
	if signer, ok := root.signers[t.device]; !ok || signer.recovery {
		return artifact.ErrAuthority
	}
	// Recheck the exact already verified signed Root's directory scope
	// without adding unverifiable metadata to RootProof.
	wire, err := candidateRecord(ctx, reader, loc, CandidateFixtureRootRecord, b.MaxRecordBytes)
	if err != nil {
		return err
	}
	envelope, err := checkedEnvelope(nextwire.RootStatement, root.ref, wire, b.MaxRecordBytes)
	if err != nil {
		return err
	}
	body, _, err := nextwire.DecodeRootBody(envelope.Body, b.MaxRecordBytes)
	if err != nil {
		return err
	}
	if body.Directory != t.anchor.body.Scope {
		return ErrReference
	}
	return nil
}
func candidateGenesisMembership(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, b CandidateFixtureBudget) error {
	if len(s.roster) != 1 || s.root.Level != 1 || len(s.root.Seals) != 1 || s.root.Seals[0].Slot != 0 {
		return ErrHandoverUnsupported
	}
	t := s.trust
	people, err := candidatePagePeople(ctx, reader, s, 0, b)
	if err != nil {
		return err
	}
	if len(people) != 1 || len(people[0].Devices) != 1 || people[0].Devices[0].Device != t.device || people[0].Devices[0].State != nextwire.ActiveDevice || !slices.Contains(people[0].Rights, nextwire.ReadRight) || !slices.Contains(people[0].Rights, nextwire.WriteRight) {
		return artifact.ErrAuthority
	}
	leaf, err := candidateFindLeaf(ctx, reader, t, s.root, t.device, b)
	if err != nil {
		return err
	}
	if len(leaf.leaf.Wraps) != 1 || leaf.leaf.Wraps[0].Device != t.device {
		return artifact.ErrAuthority
	}
	return candidateGenesisSeats(ctx, reader, t, b)
}
func candidateGenesisSeats(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, b CandidateFixtureBudget) error {
	a := t.anchor
	p, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, a.body.Keys.Seats, nextwire.SeatIndex, b.MaxPackBytes)
	if err != nil {
		return err
	}
	refs, err := nextwire.DecodeSeatIndex(p.Payload, b.Payload.MaxBytes)
	if err != nil {
		return err
	}
	if len(refs) != 1 {
		return ErrHandoverUnsupported
	}
	page, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, refs[0].Page, nextwire.SeatPage, b.MaxPackBytes)
	if err != nil {
		return err
	}
	seats, err := nextwire.DecodeSeatPage(page.Payload, b.Payload.MaxBytes)
	if err != nil {
		return err
	}
	if len(seats) != 1 || seats[0].Device != t.device || seats[0].Leaf == nil || *seats[0].Leaf != 0 || seats[0].Pause != nil {
		return artifact.ErrAuthority
	}
	return nil
}
func candidateGenesisHistory(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, loc *CandidateFixtureLocator, b CandidateFixtureBudget) error {
	a := s.trust.anchor
	pack, err := candidateFetchPack(ctx, reader, loc, a, a.body.History, nextwire.HistoryIndex, b.MaxPackBytes)
	if err != nil {
		return err
	}
	plain, err := candidateOpenPack(pack, s.key, b.Payload.MaxBytes)
	if err != nil {
		return err
	}
	defer clear(plain)
	var index struct {
		_     struct{} `cbor:",toarray"`
		Pages []nextwire.ObjectID
	}
	if err := artifact.DecodeBounded(plain, &index, b.Payload.MaxBytes); err != nil {
		return err
	}
	if index.Pages == nil || len(index.Pages) != 0 {
		return ErrHandoverUnsupported
	}
	return nil
}
