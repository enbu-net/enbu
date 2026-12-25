package nexttrust

import (
	"bytes"
	"context"
	"crypto/sha512"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

type CandidateTreeEditRecipientForTest struct {
	Device   nextwire.DeviceID
	Identity *agefile.HybridIdentity
}
type CandidateTreeEditInputForTest struct {
	Initial   CandidateFixtureInput
	Slot      uint64
	AddCard   []byte
	AddPerson nextwire.PersonID
	Removed   *CandidateTreeEditRecipientForTest
	NewSeats  []nextwire.Seat
	Readers   []CandidateTreeEditRecipientForTest
}
type CandidateTreeEditResultForTest struct {
	OldDepth, NewDepth                                           uint64
	Introduced, Retained, PathReads, Readers, RecipientHPKEOpens int
	RemovedPathKeysDenied                                        bool
}

// Exercise actual path-layer authoring and independently opened signed
// root paths. This test-only tree layer does not claim a whole valid
// membership Anchor, roster, path-index update, or retained ownership.
func CandidateEditTreeForTest(ctx context.Context, source *CandidateFixtureReader, in *CandidateTreeEditInputForTest, signer signing.Signer, b CandidateFixtureBudget) (*CandidateTreeEditResultForTest, error) {
	if source == nil || in == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateTreeEditResultForTest, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		initial := in.Initial
		initial.PathMode = CandidateFixtureDirectPath
		t, err := checkCandidateInitialTrust(ctx, reader, &initial, b)
		if err != nil {
			return nil, err
		}
		if t.device != t.grant.body.Authority || !signer.Public().Equal(t.card.Key) {
			return nil, artifact.ErrAuthority
		}
		// An actual Authority opens its own path; whole-roster scan is not
		// part of this editor measurement or necessary for tree-layer edit.
		s, _, err := candidateDeriveScope(ctx, reader, t, initial.Identity, b)
		if err != nil {
			return nil, err
		}
		defer s.close()
		edit, oldLeaf, err := candidatePrepareTreeEditForTest(ctx, reader, s, in, b)
		if err != nil {
			return nil, err
		}
		plan, err := candidateEditAuthenticatedTree(ctx, reader, s, edit, b)
		if err != nil {
			return nil, err
		}
		defer plan.close()
		root, err := candidateTreeEditedRoot(plan, t.anchor.body.Workspace, t.anchor.body.Scope, b.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		if root.Generation != s.root.Generation+1 {
			return nil, ErrLink
		}
		return candidateCheckEditedTreeForTest(ctx, source, s, plan, oldLeaf, in, signer, b)
	})
}
func candidatePrepareTreeEditForTest(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, in *CandidateTreeEditInputForTest, b CandidateFixtureBudget) (*candidateTreePathEdit, *candidateLocatedLeaf, error) {
	t := s.trust
	edit := &candidateTreePathEdit{slot: in.Slot}
	if in.Removed != nil {
		if len(in.AddCard) != 0 || in.Removed.Identity == nil || in.Removed.Device == t.device {
			return nil, nil, artifact.ErrInvalid
		}
		leaf, err := candidateFindLeaf(ctx, reader, t, s.root, in.Removed.Device, b)
		if err != nil {
			return nil, nil, err
		}
		if leaf.leaf.Index != in.Slot {
			return nil, nil, ErrReference
		}
		edit.remove = leaf.path[len(leaf.path)-1].seal.Child
		return edit, leaf, nil
	}
	card, id, err := nextwire.DecodeDeviceCard(in.AddCard, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, err
	}
	p := &nextwire.RosterPerson{ID: in.AddPerson, Leaf: &in.Slot}
	raw, leaf, pub, err := candidateAuthorNewLeaf(t.anchor.body, p, card, t.device, id, b)
	if err != nil {
		return nil, nil, err
	}
	edit.add = &candidateTreeAuthorChild{slot: in.Slot & 3, id: leaf, pub: pub}
	edit.leafWire = raw
	return edit, nil, nil
}
func candidateCheckEditedTreeForTest(ctx context.Context, source *CandidateFixtureReader, s *candidateAuthenticatedScope, plan *candidateTreePathPlan, removed *candidateLocatedLeaf, in *CandidateTreeEditInputForTest, signer signing.Signer, b CandidateFixtureBudget) (*CandidateTreeEditResultForTest, error) {
	reader, t, root, err := candidateBuildEditedTreeReadback(ctx, source, s, plan, in.NewSeats, signer, b)
	if err != nil {
		return nil, err
	}
	result := &CandidateTreeEditResultForTest{OldDepth: s.root.Level, NewDepth: root.Level, Introduced: len(plan.introduced), Retained: len(plan.retained), PathReads: plan.reads}
	for _, r := range in.Readers {
		leaf, err := candidateFindLeaf(ctx, reader, t, root, r.Device, b)
		if err != nil {
			return nil, err
		}
		secret, opens, err := candidateOpenRootSecret(t, leaf, r.Identity)
		if err != nil {
			return nil, err
		}
		same := bytes.Equal(secret, plan.secret)
		clear(secret)
		if !same {
			return nil, artifact.ErrAuthority
		}
		result.Readers++
		result.RecipientHPKEOpens += opens
	}
	if removed != nil {
		if err := candidateCheckRemovedTreePathForTest(ctx, reader, s, t, root, plan, removed, in.Removed, b); err != nil {
			return nil, err
		}
		nextScope, _, err := candidateDeriveScope(ctx, reader, t, in.Initial.Identity, b)
		if err != nil {
			return nil, err
		}
		defer nextScope.close()
		pair := &candidateTreeSplitReaderForTest{old: source, current: reader, prior: s.trust.anchorRoot}
		target := candidateTreeRemoval{slot: in.Slot, person: removed.leaf.Person, device: in.Removed.Device, leaf: removed.path[len(removed.path)-1].seal.Child}
		introduced, err := candidateVerifyTreeRemoval(ctx, pair, s, nextScope, target, b)
		if err != nil || len(introduced) != len(plan.introduced) {
			if err != nil {
				return nil, err
			}
			return nil, ErrReference
		}
		wrong := target
		wrong.slot ^= 1
		if _, err = candidateVerifyTreeRemoval(ctx, pair, s, nextScope, wrong, b); err == nil {
			return nil, ErrCandidateMembershipTransition
		}
		result.RemovedPathKeysDenied = true
	}
	return result, nil
}
func candidateBuildEditedTreeReadback(ctx context.Context, source *CandidateFixtureReader, s *candidateAuthenticatedScope, plan *candidateTreePathPlan, seats []nextwire.Seat, signer signing.Signer, b CandidateFixtureBudget, history ...[]nextwire.RecordRef) (*CandidateFixtureReader, *candidateInitialTrust, *candidateRootTree, error) {
	old := s.trust
	prev := old.anchor
	cut := *prev.body
	cut.Seq++
	cut.Previous = &prev.ref
	cut.Horizon = &prev.ref
	cut.Keys.Generation++
	cut.Keys.Tree = plan.root
	cut.Keys.Skips = []nextwire.RecordRef{prev.ref}
	if len(history) == 1 {
		cut.Keys.Skips = candidateExpectedSkips(history[0], cut.Seq)
	}
	// This tree-only test supplies exact synthetic seats. Roster and
	// other packs are not new membership proof and are not read here.
	seatObjects, err := candidateEditedTreeSeatsForTest(&cut, seats, b)
	if err != nil {
		return nil, nil, nil, err
	}
	paths, err := artifact.EncodeBounded([]any{[]any{}, []any{}}, b.Payload.MaxBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	rawPaths, pathID, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.PathIndex, paths, b.MaxPackBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	cut.Keys.Paths = pathID
	body, _, err := nextwire.EncodeAnchorBody(&cut, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	sig, err := nextwire.SignStatement(nextwire.AnchorStatement, body, old.card, signer, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	wire, ref, err := nextwire.EncodeTrustEnvelope(nextwire.AnchorStatement, body, []nextwire.Signature{sig}, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	anchor, err := CheckAnchor(old.grant, ref, wire, old.cardWire, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	objects, err := candidateTreeReadbackObjectsForTest(source, &old.anchorRoot, wire, rawPaths, plan.introduced, seatObjects)
	if err != nil {
		return nil, nil, nil, err
	}
	reader, loc, err := BuildCandidateFixtureReader([]CandidateFixtureBundle{{Role: CandidateFixtureAnchorControl, Owner: ref, Objects: objects}}, CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: 8192, MaxBytes: 32 << 20})
	if err != nil {
		return nil, nil, nil, err
	}
	t := candidateTransitionTrust(old, anchor, &loc[0], old.device)
	t.pathMode = CandidateFixtureDirectPath
	root, err := candidateReadTree(ctx, reader, t, b)
	if err != nil {
		return nil, nil, nil, err
	}
	return reader, t, root, nil
}
func candidateTreeReadbackObjectsForTest(source *CandidateFixtureReader, old *CandidateFixtureLocator, anchor, paths []byte, introduced, seats [][]byte) ([][]byte, error) {
	prior, ok := source.roots[*old]
	if !ok {
		return nil, ErrFixtureObjectMissing
	}
	// Test-only flattening. Old immutable tree objects are supplied to
	// the isolated read fixture, not treated as newly introduced or
	// proof of provider root retention.
	unique := make(map[nextwire.ObjectID][]byte, len(prior.objects)+len(introduced)+len(seats)+2)
	for id, obj := range prior.objects {
		unique[id] = obj.wire
	}
	for _, list := range [][][]byte{{anchor, paths}, introduced, seats} {
		for _, raw := range list {
			unique[nextwire.ObjectID(sha512.Sum384(raw))] = raw
		}
	}
	out := make([][]byte, 0, len(unique))
	for _, raw := range unique {
		out = append(out, raw)
	}
	return out, nil
}
func candidateEditedTreeSeatsForTest(cut *nextwire.Anchor, seats []nextwire.Seat, b CandidateFixtureBudget) ([][]byte, error) {
	seats = slices.Clone(seats)
	slices.SortFunc(seats, func(a, c nextwire.Seat) int { return bytes.Compare(a.Device[:], c.Device[:]) })
	refs := make([]nextwire.SeatRef, 0, 1+(len(seats)-1)/64)
	out := make([][]byte, 0, len(refs)+1)
	for start := 0; start < len(seats); start += 64 {
		page := seats[start:min(start+64, len(seats))]
		plain, err := nextwire.EncodeSeatPage(page, b.Payload.MaxBytes)
		if err != nil {
			return nil, err
		}
		raw, id, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.SeatPage, plain, b.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		out = append(out, raw)
		refs = append(refs, nextwire.SeatRef{First: nextwire.DeviceSeatFence(page[0].Device), Page: id})
	}
	plain, err := nextwire.EncodeSeatIndex(refs, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	raw, id, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.SeatIndex, plain, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	cut.Keys.Seats = id
	return append(out, raw), nil
}

type candidateTreeSplitReaderForTest struct {
	old, current *CandidateFixtureReader
	prior        CandidateFixtureLocator
}

func (r *candidateTreeSplitReaderForTest) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	if *loc == r.prior {
		return r.old.Get(ctx, loc, id, maxBytes)
	}
	return r.current.Get(ctx, loc, id, maxBytes)
}
