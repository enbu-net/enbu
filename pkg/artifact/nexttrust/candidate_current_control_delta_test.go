package nexttrust

import (
	"context"
	"maps"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type CandidateCurrentControlDeltaForTest struct {
	Removed, Added CandidateCurrentControlIDsForTest
}

// ApplyCandidateCurrentControlDeltaForTest is a pure observation
// projection, not an authorization, deletion or retention decision.
func ApplyCandidateCurrentControlDeltaForTest(before CandidateCurrentControlIDsForTest, d *CandidateCurrentControlDeltaForTest) (CandidateCurrentControlIDsForTest, error) {
	if before == nil || d == nil || d.Removed == nil || d.Added == nil {
		return nil, artifact.ErrInvalid
	}
	out := maps.Clone(before)
	for id, kind := range d.Removed {
		if kind == 0 || out[id] != kind || d.Added[id] != 0 {
			return nil, ErrReference
		}
		delete(out, id)
	}
	for id, kind := range d.Added {
		if kind == 0 || id == (nextwire.ObjectID{}) || out[id] != 0 {
			return nil, ErrReference
		}
		out[id] = kind
	}
	return out, nil
}

type candidateControlDeltaObserver struct {
	old, next             *candidateAuthenticatedScope
	oldReader, nextReader candidateObjectReader
	b                     CandidateFixtureBudget
	delta                 CandidateCurrentControlDeltaForTest
}

// Independently reopens the two actual consecutive verified contexts
// and observes the bounded affected-path/index delta. No whole tree
// scan, no member's private identity, no route mutation.
func CandidateObserveCurrentControlDeltaForTest(ctx context.Context, oldSource, nextSource *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior, current *CandidateScaleAuthorityReceipt, in *CandidateScaleAdmissionInput, b CandidateFixtureBudget) (*CandidateCurrentControlDeltaForTest, error) {
	if oldSource == nil || nextSource == nil || initial == nil || in == nil || !prior.valid() || !current.valid() {
		return nil, artifact.ErrInvalid
	}
	old, newProof := prior.proof, current.proof
	if old.pathMode != CandidateFixturePositionalIndexedPath || newProof.pathMode != old.pathMode || !sameCandidatePinIdentity(&old.value, &newProof.value) || newProof.value.Sequence != old.value.Sequence+1 || newProof.anchors[len(newProof.anchors)-2] != old.value.Anchor {
		return nil, ErrCandidatePinLink
	}
	return secretmem.Run(func() (*CandidateCurrentControlDeltaForTest, error) {
		r1, err := oldSource.openScaleOperation(old, nil)
		if err != nil {
			return nil, err
		}
		r2, err := nextSource.openScaleOperation(newProof, nil)
		if err != nil {
			return nil, err
		}
		before, err := candidateReopenScaleAuthorityReceipt(ctx, r1, initial, old, b)
		if err != nil {
			return nil, err
		}
		defer before.scope.close()
		after, err := candidateReopenScaleAuthorityReceipt(ctx, r2, initial, newProof, b)
		if err != nil {
			return nil, err
		}
		defer after.scope.close()
		obs := &candidateControlDeltaObserver{old: before.scope, next: after.scope, oldReader: r1, nextReader: r2, b: b, delta: CandidateCurrentControlDeltaForTest{Removed: make(CandidateCurrentControlIDsForTest), Added: make(CandidateCurrentControlIDsForTest)}}
		if err = obs.checkOrdinary(ctx, in); err != nil {
			return nil, err
		}
		if err = obs.treeRemoved(ctx, in.Slot); err != nil {
			return nil, err
		}
		if err = obs.indexesRemoved(ctx); err != nil {
			return nil, err
		}
		if err = obs.introduced(ctx, &newProof.cut.Anchor, in.Approval.ExpectedDevice); err != nil {
			return nil, err
		}
		return &obs.delta, nil
	})
}
func (o *candidateControlDeltaObserver) checkOrdinary(ctx context.Context, in *CandidateScaleAdmissionInput) error {
	old, next := o.old, o.next
	id := in.Approval.ExpectedDevice
	if old.membership == nil || next.membership == nil || old.membership.hasDevice(id) || old.membership.hasLeaf(in.Slot) || !next.membership.hasDevice(id) || !next.membership.hasLeaf(in.Slot) || next.root.Generation != old.root.Generation+1 {
		return ErrHandoverUnsupported
	}
	if len(next.membership.addedDevices) != len(old.membership.addedDevices)+1 || len(next.membership.addedLeaves) != len(old.membership.addedLeaves)+1 {
		return ErrHandoverUnsupported
	}
	role, err := next.roleFor(ctx, o.nextReader, id, nil, o.b)
	if err != nil {
		return err
	}
	if role.person.ID != in.Person || role.person.Leaf == nil || *role.person.Leaf != in.Slot || len(role.person.Devices) != 1 || role.person.Devices[0].Device != id {
		return ErrReference
	}
	return nil
}
func (o *candidateControlDeltaObserver) remove(id nextwire.ObjectID, kind CandidateControlKindForTest) error {
	if id == (nextwire.ObjectID{}) || o.delta.Removed[id] != 0 {
		return ErrReference
	}
	o.delta.Removed[id] = kind
	return nil
}
func (o *candidateControlDeltaObserver) treeRemoved(ctx context.Context, slot uint64) error {
	old, next := o.old, o.next
	if err := o.remove(old.trust.anchor.body.Keys.Tree, controlTreeRoot); err != nil {
		return err
	}
	if next.root.Level != old.root.Level {
		if old.root.Level == 0 || old.root.Level >= 32 || next.root.Level != old.root.Level+1 || slot != candidateWidth(old.root.Level) {
			return ErrHandoverUnsupported
		}
		// All previously owned descendants retained under verified promotion.
		return nil
	}
	node := &candidateTreeNode{Level: old.root.Level, Generation: old.root.Generation, Seals: old.root.Seals}
	for node.Level > 0 {
		level := node.Level - 1
		childSlot := (slot >> (2 * level)) & 3
		seal := candidateOptionalTreeSeal(node.Seals, childSlot)
		if seal == nil {
			return nil
		}
		if level == 0 {
			return ErrReference
		} // new person must not replace a leaf
		if err := o.remove(seal.Child, controlTreeNode); err != nil {
			return err
		}
		index, err := candidateTreeChildIndex(node.Index, childSlot)
		if err != nil {
			return err
		}
		node, err = candidateReadNode(ctx, o.oldReader, old.trust, seal.Child, level, index, node.Generation, o.b)
		if err != nil {
			return err
		}
	}
	return ErrReference
}
func observedRosterPageIDs(refs []nextwire.RosterRef) []nextwire.ObjectID {
	ids := make([]nextwire.ObjectID, len(refs))
	for i := range refs {
		ids[i] = refs[i].Page
	}
	return ids
}
func observedSeatPageIDs(refs []nextwire.SeatRef) []nextwire.ObjectID {
	ids := make([]nextwire.ObjectID, len(refs))
	for i := range refs {
		ids[i] = refs[i].Page
	}
	return ids
}
func observedUniqueIDs(ids []nextwire.ObjectID) (map[nextwire.ObjectID]bool, error) {
	out := make(map[nextwire.ObjectID]bool, len(ids))
	for _, id := range ids {
		if id == (nextwire.ObjectID{}) || out[id] {
			return nil, ErrReference
		}
		out[id] = true
	}
	return out, nil
}
func (o *candidateControlDeltaObserver) replacedPages(old, next []nextwire.ObjectID, kind CandidateControlKindForTest) error {
	previous, err := observedUniqueIDs(old)
	if err != nil {
		return err
	}
	current, err := observedUniqueIDs(next)
	if err != nil {
		return err
	}
	for id := range previous {
		if !current[id] {
			if err = o.remove(id, kind); err != nil {
				return err
			}
		}
	}
	return nil
}
func (o *candidateControlDeltaObserver) indexesRemoved(ctx context.Context) error {
	old, next := o.old, o.next
	a, b := old.trust.anchor.body.Keys, next.trust.anchor.body.Keys
	for _, idx := range []struct {
		old, next nextwire.ObjectID
		kind      CandidateControlKindForTest
	}{{a.Roster, b.Roster, controlRosterIndex}, {a.Seats, b.Seats, controlSeatIndex}, {a.Paths, b.Paths, controlPathIndex}} {
		if idx.old == idx.next {
			return ErrReference
		}
		if err := o.remove(idx.old, idx.kind); err != nil {
			return err
		}
	}
	if err := o.replacedPages(observedRosterPageIDs(old.roster), observedRosterPageIDs(next.roster), controlRosterPage); err != nil {
		return err
	}
	before, err := candidateReadSeatIndex(ctx, o.oldReader, old.trust, o.b)
	if err != nil {
		return err
	}
	after, err := candidateReadSeatIndex(ctx, o.nextReader, next.trust, o.b)
	if err != nil {
		return err
	}
	if err = o.replacedPages(observedSeatPageIDs(before), observedSeatPageIDs(after), controlSeatPage); err != nil {
		return err
	}
	if old.trust.positionalIndex == nil || next.trust.positionalIndex == nil {
		return ErrReference
	}
	return o.replacedPages(old.trust.positionalIndex.Pages, next.trust.positionalIndex.Pages, controlPathPage)
}
func observedPackKind(kind nextwire.ContentKind) CandidateControlKindForTest {
	switch kind {
	case nextwire.TreeRoot:
		return controlTreeRoot
	case nextwire.TreeNode:
		return controlTreeNode
	case nextwire.TreeLeaf:
		return controlTreeLeaf
	case nextwire.RosterIndex:
		return controlRosterIndex
	case nextwire.RosterPage:
		return controlRosterPage
	case nextwire.SeatIndex:
		return controlSeatIndex
	case nextwire.SeatPage:
		return controlSeatPage
	case nextwire.PathIndex:
		return controlPathIndex
	case nextwire.PathPage:
		return controlPathPage
	default:
		return 0
	}
}
func (o *candidateControlDeltaObserver) introduced(ctx context.Context, loc *CandidateFixtureLocator, expected nextwire.DeviceID) error {
	session := candidateExactOCISession(o.nextReader)
	if session == nil {
		return artifact.ErrInvalid
	}
	descriptors, err := session.candidateManifestDescriptors(ctx, loc)
	if err != nil {
		return err
	}
	for id := range descriptors {
		if id == loc.Owner.Object {
			continue
		}
		// Explicit owned root, not current logical route with old hint fallback.
		wire, err := session.Get(ctx, loc, id, o.b.MaxPackBytes)
		if err != nil {
			return err
		}
		kind, err := o.introducedKind(wire, id, expected)
		if err != nil {
			return err
		}
		if o.delta.Added[id] != 0 {
			return ErrReference
		}
		o.delta.Added[id] = kind
	}
	if o.delta.Added[nextwire.ObjectID(expected)] != controlCard {
		return ErrReference
	}
	return nil
}
func (o *candidateControlDeltaObserver) introducedKind(wire []byte, id nextwire.ObjectID, expected nextwire.DeviceID) (CandidateControlKindForTest, error) {
	p, actual, err := nextwire.DecodePack(wire, o.b.MaxPackBytes)
	if err == nil {
		a := o.next.trust.anchor.body
		kind := observedPackKind(p.Content)
		if id != actual || kind == 0 || p.Workspace != a.Workspace || p.Scope != a.Scope {
			return 0, ErrReference
		}
		return kind, nil
	}
	_, device, err := nextwire.DecodeDeviceCard(wire, o.b.MaxRecordBytes)
	if err != nil || device != expected || id != nextwire.ObjectID(device) {
		return 0, ErrReference
	}
	return controlCard, nil
}

func TestCurrentControlDeltaPureRejection(t *testing.T) {
	t.Parallel()
	a, b := nextwire.ObjectID{1}, nextwire.ObjectID{2}
	base := CandidateCurrentControlIDsForTest{a: controlTreeRoot}
	for _, d := range []CandidateCurrentControlDeltaForTest{
		{Removed: CandidateCurrentControlIDsForTest{b: controlTreeRoot}, Added: CandidateCurrentControlIDsForTest{}},
		{Removed: CandidateCurrentControlIDsForTest{a: controlCard}, Added: CandidateCurrentControlIDsForTest{}},
		{Removed: CandidateCurrentControlIDsForTest{}, Added: CandidateCurrentControlIDsForTest{a: controlCard}},
		{Removed: CandidateCurrentControlIDsForTest{a: controlTreeRoot}, Added: CandidateCurrentControlIDsForTest{a: controlTreeRoot}},
		{Removed: CandidateCurrentControlIDsForTest{}, Added: CandidateCurrentControlIDsForTest{{}: controlCard}},
	} {
		if got, e := ApplyCandidateCurrentControlDeltaForTest(base, &d); got != nil || e == nil {
			t.Fatal("invalid projection accepted")
		}
	}
	if len(base) != 1 || base[a] != controlTreeRoot {
		t.Fatal("source mutated")
	}
}
