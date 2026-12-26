package nexttrust

import (
	"context"
	"maps"
	"math"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// Test-only observations of current signed control objects. No result
// authorizes dropping a route or a root, and no member secret is exposed.
type CandidateControlKindForTest uint8

const (
	controlTreeRoot CandidateControlKindForTest = iota + 1
	controlTreeNode
	controlTreeLeaf
	controlCard
	controlRosterIndex
	controlRosterPage
	controlSeatIndex
	controlSeatPage
	controlPathIndex
	controlPathPage
)

type CandidateCurrentControlIDsForTest map[nextwire.ObjectID]CandidateControlKindForTest
type CandidateCurrentControlObservationForTest struct {
	IDs                              CandidateCurrentControlIDsForTest
	People, Devices                  int
	Owned, Retained, HistoricalHints int
}
type controlGraphPosition struct{ layer, index uint64 }
type controlGraphPerson struct {
	person  nextwire.PersonID
	devices map[nextwire.DeviceID]bool
}
type candidateControlGraphOracle struct {
	reader     candidateObjectReader
	s          *candidateAuthenticatedScope
	b          CandidateFixtureBudget
	ids        CandidateCurrentControlIDsForTest
	leaves     map[uint64]controlGraphPerson
	devices    map[nextwire.DeviceID]uint64
	positions  map[controlGraphPosition]nextwire.ObjectID
	seenLeaves map[uint64]bool
}

func (o *candidateControlGraphOracle) add(id nextwire.ObjectID, kind CandidateControlKindForTest) error {
	if id == (nextwire.ObjectID{}) || o.ids[id] != 0 {
		return ErrReference
	}
	if len(o.ids) >= o.b.Payload.MaxItems {
		return nextwire.ErrPayloadBudget
	}
	o.ids[id] = kind
	return nil
}

// CandidateObserveCurrentControlForTest deliberately walks the actual
// complete current graph. It is a validation/measurement oracle, never
// part of ordinary selected-path reads or authorization.
func CandidateObserveCurrentControlForTest(ctx context.Context, source *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, b CandidateFixtureBudget) (*CandidateCurrentControlObservationForTest, error) {
	if source == nil || initial == nil || !prior.valid() || prior.proof.pathMode != CandidateFixturePositionalIndexedPath {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateCurrentControlObservationForTest, error) {
		reader, err := source.openScaleOperation(prior.proof, nil)
		if err != nil {
			return nil, err
		}
		current, err := candidateReopenScaleAuthorityReceipt(ctx, reader, initial, prior.proof, b)
		if err != nil {
			return nil, err
		}
		defer current.scope.close()
		o := &candidateControlGraphOracle{reader: reader, s: current.scope, b: b, ids: make(CandidateCurrentControlIDsForTest), leaves: make(map[uint64]controlGraphPerson), devices: make(map[nextwire.DeviceID]uint64), positions: make(map[controlGraphPosition]nextwire.ObjectID), seenLeaves: make(map[uint64]bool)}
		if err = o.roster(ctx); err != nil {
			return nil, err
		}
		if err = o.seats(ctx); err != nil {
			return nil, err
		}
		if err = o.tree(ctx); err != nil {
			return nil, err
		}
		if err = o.paths(ctx); err != nil {
			return nil, err
		}
		return o.observeOwners(ctx, source, prior)
	})
}
func (o *candidateControlGraphOracle) roster(ctx context.Context) error {
	s := o.s
	if s.membership == nil {
		return ErrHandoverUnsupported
	}
	if _, err := s.readCompleteRosterInventory(ctx, o.reader, o.b); err != nil {
		return err
	}
	if err := o.add(s.trust.anchor.body.Keys.Roster, controlRosterIndex); err != nil {
		return err
	}
	for i := range s.roster {
		if err := o.add(s.roster[i].Page, controlRosterPage); err != nil {
			return err
		}
		people, err := candidatePagePeople(ctx, o.reader, s, i, o.b)
		if err != nil {
			return err
		}
		for j := range people {
			if err = o.person(ctx, &people[j]); err != nil {
				return err
			}
		}
	}
	return nil
}
func (o *candidateControlGraphOracle) person(ctx context.Context, p *nextwire.RosterPerson) error {
	// B0 deliberately restricts to active persons in the already verified
	// monotonic membership fixture, not suspended/recovery semantics.
	if p.Leaf == nil || !o.s.membership.hasLeaf(*p.Leaf) || len(p.Devices) == 0 {
		return ErrHandoverUnsupported
	}
	slot := *p.Leaf
	if _, ok := o.leaves[slot]; ok {
		return ErrReference
	}
	person := controlGraphPerson{person: p.ID, devices: make(map[nextwire.DeviceID]bool, len(p.Devices))}
	for _, d := range p.Devices {
		if d.State != nextwire.ActiveDevice || !o.s.membership.hasDevice(d.Device) {
			return ErrHandoverUnsupported
		}
		if _, ok := o.devices[d.Device]; ok {
			return ErrReference
		}
		if _, err := candidateCard(ctx, o.reader, o.s.trust, d.Device, o.b); err != nil {
			return err
		}
		if d.Device != o.s.trust.grant.body.Authority {
			if err := o.add(nextwire.ObjectID(d.Device), controlCard); err != nil {
				return err
			}
		}
		o.devices[d.Device] = slot
		person.devices[d.Device] = true
	}
	o.leaves[slot] = person
	return nil
}
func (o *candidateControlGraphOracle) seats(ctx context.Context) error {
	t := o.s.trust
	if err := o.add(t.anchor.body.Keys.Seats, controlSeatIndex); err != nil {
		return err
	}
	refs, err := candidateReadSeatIndex(ctx, o.reader, t, o.b)
	if err != nil {
		return err
	}
	seen := make(map[nextwire.DeviceID]bool, len(o.devices))
	for i := range refs {
		if err = o.add(refs[i].Page, controlSeatPage); err != nil {
			return err
		}
		seats, err := candidateReadSeatPage(ctx, o.reader, t, refs, i, o.b)
		if err != nil {
			return err
		}
		for _, seat := range seats {
			slot, ok := o.devices[seat.Device]
			if !ok || seat.Leaf == nil || *seat.Leaf != slot || seat.Pause != nil || seen[seat.Device] {
				return ErrReference
			}
			seen[seat.Device] = true
		}
	}
	if len(seen) != len(o.devices) {
		return ErrReference
	}
	return nil
}
func (o *candidateControlGraphOracle) tree(ctx context.Context) error {
	root := o.s.root
	id := o.s.trust.anchor.body.Keys.Tree
	if err := o.add(id, controlTreeRoot); err != nil {
		return err
	}
	o.positions[controlGraphPosition{}] = id
	initial := &candidateTreeNode{Generation: root.Generation, Level: root.Level, Seals: root.Seals}
	if err := o.walk(ctx, initial); err != nil {
		return err
	}
	if len(o.seenLeaves) != len(o.leaves) {
		return ErrReference
	}
	return nil
}
func (o *candidateControlGraphOracle) walk(ctx context.Context, parent *candidateTreeNode) error {
	if parent.Level == 0 || parent.Level > o.s.root.Level {
		return ErrLink
	}
	for i := range parent.Seals {
		seal := &parent.Seals[i]
		index, err := candidateTreeChildIndex(parent.Index, seal.Slot)
		if err != nil {
			return err
		}
		if parent.Level == 1 {
			if err = o.leaf(ctx, seal.Child, index); err != nil {
				return err
			}
			continue
		}
		if err = o.add(seal.Child, controlTreeNode); err != nil {
			return err
		}
		level := parent.Level - 1
		node, err := candidateReadNode(ctx, o.reader, o.s.trust, seal.Child, level, index, parent.Generation, o.b)
		if err != nil {
			return err
		}
		pos := controlGraphPosition{layer: o.s.root.Level - level, index: index}
		if _, ok := o.positions[pos]; ok {
			return ErrReference
		}
		o.positions[pos] = seal.Child
		if err = o.walk(ctx, node); err != nil {
			return err
		}
	}
	return nil
}
func (o *candidateControlGraphOracle) leaf(ctx context.Context, id nextwire.ObjectID, index uint64) error {
	expected, ok := o.leaves[index]
	if !ok || o.seenLeaves[index] {
		return ErrReference
	}
	if err := o.add(id, controlTreeLeaf); err != nil {
		return err
	}
	leaf, err := candidateReadLeafObject(ctx, o.reader, o.s.trust, id, index, o.b)
	if err != nil {
		return err
	}
	if leaf.Person != expected.person || len(leaf.Wraps) != len(expected.devices) {
		return ErrReference
	}
	for _, wrap := range leaf.Wraps {
		if !expected.devices[wrap.Device] {
			return ErrReference
		}
	}
	o.seenLeaves[index] = true
	return nil
}
func (o *candidateControlGraphOracle) paths(ctx context.Context) error {
	t := o.s.trust
	idx := t.positionalIndex
	if idx == nil {
		return ErrReference
	}
	if err := o.add(t.anchor.body.Keys.Paths, controlPathIndex); err != nil {
		return err
	}
	depth := o.s.root.Level
	sub := candidateSubRoot(depth)
	seen := make(map[controlGraphPosition]bool)
	for i, row := range idx.Upper {
		if err := o.pathRow(row, uint64(i)+1, 0, seen); err != nil {
			return err
		}
	}
	for ordinal, id := range idx.Pages {
		if err := o.add(id, controlPathPage); err != nil {
			return err
		}
		p, err := candidateFetchPack(ctx, o.reader, &t.anchorRoot, t.anchor, id, nextwire.PathPage, o.b.MaxPackBytes)
		if err != nil {
			return err
		}
		page, err := nextwire.DecodePathPage(p.Payload, depth, o.b.Payload)
		if err != nil {
			return err
		}
		for rel, row := range page {
			width := candidateWidth(uint64(rel))
			if uint64(ordinal) > math.MaxUint64/width {
				return nextwire.ErrPayloadBudget
			}
			if err = o.pathRow(row, sub+uint64(rel), uint64(ordinal)*width, seen); err != nil {
				return err
			}
		}
	}
	expected := len(o.positions)
	if sub > 0 {
		expected--
	}
	if len(seen) != expected {
		return ErrReference
	}
	return nil
}
func (o *candidateControlGraphOracle) pathRow(row []*nextwire.ObjectID, layer, offset uint64, seen map[controlGraphPosition]bool) error {
	for i, id := range row {
		if id == nil {
			continue
		}
		if uint64(i) > math.MaxUint64-offset {
			return nextwire.ErrPayloadBudget
		}
		at := controlGraphPosition{layer: layer, index: offset + uint64(i)}
		actual, ok := o.positions[at]
		if !ok || actual != *id || seen[at] {
			return ErrReference
		}
		seen[at] = true
	}
	return nil
}
func (o *candidateControlGraphOracle) observeOwners(ctx context.Context, source *CandidateDeltaFixtureReader, prior *CandidateScaleAuthorityReceipt) (*CandidateCurrentControlObservationForTest, error) {
	loc := prior.proof.cut.Anchor
	binding, ok := source.byFull[loc]
	if !ok {
		return nil, ErrReference
	}
	session := candidateExactOCISession(o.reader)
	if session == nil {
		return nil, artifact.ErrInvalid
	}
	owned, err := session.candidateManifestDescriptors(ctx, &loc)
	if err != nil {
		return nil, err
	}
	out := &CandidateCurrentControlObservationForTest{IDs: maps.Clone(o.ids), People: len(o.leaves), Devices: len(o.devices)}
	for id := range o.ids {
		_, own := owned[id]
		_, retained := binding.Retained[id]
		if own == retained {
			return nil, ErrReference
		}
		if own {
			out.Owned++
		} else {
			out.Retained++
		}
	}
	out.HistoricalHints = len(binding.Retained) - out.Retained
	return out, nil
}
