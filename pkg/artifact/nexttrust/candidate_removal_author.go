package nexttrust

import (
	"context"
	"crypto/hpke"
	"crypto/rand"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

type CandidateReaderRemovalPlan struct {
	Cut          CandidateFixtureCut
	Bundles      []CandidateFixtureBundle
	Removed      nextwire.DeviceID
	Generation   uint64
	RekeyPending bool
}

// PrepareCandidateReaderRemoval makes the immediate authenticated
// membership/key cut. It preserves previously known material DEKs and
// chunks for the explicit following re-encryption step. It does not
// erase old known data or claim re-encryption already completed.
func PrepareCandidateReaderRemoval(ctx context.Context, source *CandidateFixtureReader, in *CandidateReaderRemovalInput, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateReaderRemovalPlan, error) {
	if source == nil || in == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	if b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxMaterialBytes < 0 || b.MaxPlanBytes <= 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateReaderRemovalPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		base, err := candidateOpenRemovalAuthor(ctx, reader, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer base.scope.close()
		if base.scope.trust.device != base.scope.trust.grant.body.Authority || !signer.Public().Equal(base.scope.trust.card.Key) {
			return nil, artifact.ErrAuthority
		}
		return candidateAuthorImmediateRemoval(ctx, reader, base, in, signer, b)
	})
}
func candidateAuthorImmediateRemoval(ctx context.Context, reader candidateObjectReader, base *candidateRemovalAuthorBase, in *CandidateReaderRemovalInput, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateReaderRemovalPlan, error) {
	s := base.scope
	old := s.trust.anchor
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	defer clear(secret)
	key, err := candidateScopeKey(secret, old.body.Workspace, old.body.Scope, 3)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	if old.body.Seq != 2 || old.body.Keys.Generation != 2 {
		return nil, ErrHandoverUnsupported
	}
	cut := &nextwire.Anchor{Workspace: old.body.Workspace, Scope: old.body.Scope, Grant: old.grant.ref, Seq: 3, Previous: &old.ref, Horizon: &old.ref, Keys: nextwire.KeysHead{Root: old.body.Keys.Root, Recovery: []nextwire.RecoverySeal{}, Generation: 3, Skips: []nextwire.RecordRef{old.ref, base.admission.ref}}}
	control, err := candidateAuthorRemovalControl(ctx, reader, base, cut, secret, key, b.Fixture)
	if err != nil {
		return nil, err
	}
	core, err := replayEpochCore(old, base.snapshot.candidates, nil, b.Fixture.Replay)
	if err != nil {
		return nil, err
	}
	if len(core.live) != 1 || core.live[0].Value == nil || core.live[0].Value.Material.Blob == nil || len(core.applied) != 0 {
		return nil, ErrHandoverUnsupported
	}
	snap, cov, err := candidateAuthorProjectionWithKey(core, cut, key, b.Fixture)
	if err != nil {
		return nil, err
	}
	history, err := candidateAuthorRemovalHistory(base, cut, key, b.Fixture)
	if err != nil {
		return nil, err
	}
	chunks, err := candidateAuthorCutChunks(ctx, reader, s, core, &in.Previous.Snapshot, b)
	if err != nil {
		return nil, err
	}
	snapshot := append([][]byte{snap, history, base.history[1]}, chunks...)
	return candidateSealReaderRemoval(ctx, base, cut, control, snapshot, cov, signer, b)
}
func candidateAuthorRemovalControl(ctx context.Context, reader candidateObjectReader, base *candidateRemovalAuthorBase, cut *nextwire.Anchor, secret, key []byte, b CandidateFixtureBudget) ([][]byte, error) {
	people := make([]nextwire.RosterPerson, 0, 1)
	for i := range base.people {
		p := &base.people[i]
		if p.ID != base.participant.person.ID {
			people = append(people, *p)
		}
	}
	if len(people) != 1 {
		return nil, ErrCandidateMembershipTransition
	}
	roster, err := candidateAuthorMembershipRoster(people, cut, key, b)
	if err != nil {
		return nil, err
	}
	tree, err := candidateAuthorRemovalTree(ctx, reader, base, cut, secret, b)
	if err != nil {
		return nil, err
	}
	seats, err := candidateAuthorRemainingSeat(base.scope.trust.device, cut, b)
	if err != nil {
		return nil, err
	}
	roster = append(roster, tree...)
	return append(roster, seats...), nil
}
func candidateAuthorRemovalTree(ctx context.Context, reader candidateObjectReader, base *candidateRemovalAuthorBase, cut *nextwire.Anchor, secret []byte, b CandidateFixtureBudget) ([][]byte, error) {
	s := base.scope
	t := s.trust
	found, err := candidateFindLeaf(ctx, reader, t, s.root, t.device, b)
	if err != nil {
		return nil, err
	}
	if len(found.path) != 1 || found.leaf.Index != 0 {
		return nil, ErrHandoverUnsupported
	}
	id := found.path[0].seal.Child
	leaf, err := reader.Get(ctx, &t.anchorRoot, id, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	pub, err := hpke.MLKEM768X25519().NewPublicKey(found.leaf.Public)
	if err != nil {
		return nil, err
	}
	seal, err := candidateAuthorReaderSeal(cut, 0, id, pub, secret)
	if err != nil {
		return nil, err
	}
	plain, err := artifact.EncodeBounded(&candidateRootTree{Generation: 3, Level: 1, Seals: []candidateChildSeal{seal}, MadeBy: t.device}, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	tree, ref, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.TreeRoot, plain, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	cut.Keys.Tree = ref
	pathsID := t.anchor.body.Keys.Paths
	paths, err := reader.Get(ctx, &t.anchorRoot, pathsID, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	cut.Keys.Paths = pathsID
	// Removed leaf/card are not copied into the new root.
	return [][]byte{leaf, tree, paths}, nil
}
func candidateAuthorRemainingSeat(device nextwire.DeviceID, cut *nextwire.Anchor, b CandidateFixtureBudget) ([][]byte, error) {
	leaf := uint64(0)
	plain, err := nextwire.EncodeSeatPage([]nextwire.Seat{{Device: device, Leaf: &leaf}}, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	page, id, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.SeatPage, plain, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	idx, err := nextwire.EncodeSeatIndex([]nextwire.SeatRef{{First: nextwire.DeviceSeatFence(device), Page: id}}, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	index, ref, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.SeatIndex, idx, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	cut.Keys.Seats = ref
	return [][]byte{page, index}, nil
}
func candidateAuthorRemovalHistory(base *candidateRemovalAuthorBase, cut *nextwire.Anchor, key []byte, b CandidateFixtureBudget) ([]byte, error) {
	plain, err := artifact.EncodeBounded(&candidateFirstHistoryIndex{Pages: []nextwire.ObjectID{base.historyID}}, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	wire, id, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryIndex, key, plain, b.Payload.MaxBytes, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	cut.History = id
	return wire, nil
}
func candidateSealReaderRemoval(ctx context.Context, base *candidateRemovalAuthorBase, cut *nextwire.Anchor, control, snapshot [][]byte, cov []byte, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateReaderRemovalPlan, error) {
	t := base.scope.trust
	body, _, err := nextwire.EncodeAnchorBody(cut, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	sig, err := nextwire.SignStatement(nextwire.AnchorStatement, body, t.card, signer, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	wire, ref, err := nextwire.EncodeTrustEnvelope(nextwire.AnchorStatement, body, []nextwire.Signature{sig}, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bundles := []CandidateFixtureBundle{{Role: CandidateFixtureAnchorControl, Owner: ref, Objects: append([][]byte{wire}, control...)}, {Role: CandidateFixtureSnapshotRoot, Owner: ref, Objects: snapshot}, {Role: CandidateFixtureCoverageRoot, Owner: ref, Objects: [][]byte{cov}}}
	_, locs, err := BuildCandidateFixtureReader(bundles, CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: b.MaxChunks + 16, MaxBytes: b.MaxPlanBytes})
	if err != nil {
		return nil, err
	}
	return &CandidateReaderRemovalPlan{Cut: CandidateFixtureCut{Anchor: locs[0], Snapshot: locs[1], Coverage: locs[2]}, Bundles: bundles, Removed: base.device, Generation: 3, RekeyPending: true}, nil
}
