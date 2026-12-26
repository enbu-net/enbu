package nextrepo

import (
	"crypto/rand"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type genesisPacks struct {
	a                          *genesisAuthor
	key                        []byte
	membership                 nextwire.MembershipDigest
	roster, seats, tree, paths nextwire.ObjectID
	control, snapshot          [][]byte
	coverage                   []byte
}

func (p *genesisPacks) makeControl(name string, rootSecret []byte) error {
	var person nextwire.PersonID
	var approval nextwire.ApprovalID
	if _, err := rand.Read(person[:]); err != nil {
		return err
	}
	if _, err := rand.Read(approval[:]); err != nil {
		return err
	}
	if err := p.makeRoster(person, approval, name); err != nil {
		return err
	}
	if err := p.makeTree(person, rootSecret); err != nil {
		return err
	}
	return p.makeSeatAndPath()
}
func (p *genesisPacks) makeRoster(person nextwire.PersonID, approval nextwire.ApprovalID, name string) error {
	a := p.a
	leaf := uint64(0)
	people := []nextwire.RosterPerson{{ID: person, Name: name, Rights: []nextwire.RosterRight{nextwire.ReadRight, nextwire.WriteRight}, Leaf: &leaf, Devices: []nextwire.RosterDevice{{Device: a.device, Approval: approval, State: nextwire.ActiveDevice}}}}
	plain, err := nextwire.EncodeRosterPage(people, a.budget.Payload.MaxBytes)
	if err != nil {
		return err
	}
	defer clear(plain)
	pageKey := make([]byte, 32)
	if _, err = rand.Read(pageKey); err != nil {
		return err
	}
	defer clear(pageKey)
	page, id, err := a.sealedPack(nextwire.RosterPage, pageKey, plain)
	if err != nil {
		return err
	}
	wrapped, err := a.wrapPage(p.key, pageKey, id)
	if err != nil {
		return err
	}
	refs := []nextwire.RosterRef{{First: person, Page: id, Key: wrapped}}
	p.membership, err = nextwire.IndexedRosterCommitment(refs, [][]byte{plain}, a.budget.Payload.MaxBytes, a.budget.Payload.MaxBytes)
	if err != nil {
		return err
	}
	indexPlain, err := nextwire.EncodeRosterIndex(refs, a.budget.Payload.MaxBytes)
	if err != nil {
		return err
	}
	defer clear(indexPlain)
	index, ref, err := a.sealedPack(nextwire.RosterIndex, p.key, indexPlain)
	if err != nil {
		return err
	}
	p.roster = ref
	p.control = append(p.control, page, index)
	return nil
}
func (p *genesisPacks) makeSeatAndPath() error {
	a := p.a
	leaf := uint64(0)
	plain, err := nextwire.EncodeSeatPage([]nextwire.Seat{{Device: a.device, Leaf: &leaf}}, a.budget.Payload.MaxBytes)
	if err != nil {
		return err
	}
	page, id, err := a.pack(nextwire.SeatPage, plain)
	if err != nil {
		return err
	}
	indexPlain, err := nextwire.EncodeSeatIndex([]nextwire.SeatRef{{First: nextwire.DeviceSeatFence(a.device), Page: id}}, a.budget.Payload.MaxBytes)
	if err != nil {
		return err
	}
	index, ref, err := a.pack(nextwire.SeatIndex, indexPlain)
	if err != nil {
		return err
	}
	p.seats = ref
	p.control = append(p.control, page, index)
	if a.budget.PositionalPath {
		return p.makePositionalPath()
	}
	pathsPlain, err := artifact.EncodeBounded([]any{[]any{}, []any{}}, a.budget.Payload.MaxBytes)
	if err != nil {
		return err
	}
	paths, pathID, err := a.pack(nextwire.PathIndex, pathsPlain)
	if err != nil {
		return err
	}
	p.paths = pathID
	p.control = append(p.control, paths)
	return nil
}

// The normative depth-one path page lists the exact signed root and
// no leaf; the leaf is reached through the root's own authenticated seal.
func (p *genesisPacks) makePositionalPath() error {
	a := p.a
	pagePlain, err := nextwire.EncodePathPage(nextwire.PathPagePayload{{&p.tree}}, 1, a.budget.Payload)
	if err != nil {
		return err
	}
	page, id, err := a.pack(nextwire.PathPage, pagePlain)
	if err != nil {
		return err
	}
	indexPlain, err := nextwire.EncodePathIndex(&nextwire.PathIndexPayload{Upper: [][]*nextwire.ObjectID{}, Pages: []nextwire.ObjectID{id}}, 1, a.budget.Payload)
	if err != nil {
		return err
	}
	index, ref, err := a.pack(nextwire.PathIndex, indexPlain)
	if err != nil {
		return err
	}
	p.paths = ref
	p.control = append(p.control, page, index)
	return nil
}
func (p *genesisPacks) makeAnchor(grant nextwire.RecordRef) ([]byte, nextwire.RecordRef, error) {
	a := p.a
	digest, refs, err := p.makeData()
	if err != nil {
		return nil, nextwire.RecordRef{}, err
	}
	body, _, err := nextwire.EncodeAnchorBody(&nextwire.Anchor{Workspace: a.workspace, Scope: a.scope, Grant: grant, Snapshot: refs.snapshot, SnapshotDigest: digest, History: refs.history, Coverage: refs.coverage, Keys: nextwire.KeysHead{Root: a.root, Recovery: []nextwire.RecoverySeal{}, Roster: p.roster, Seats: p.seats, Tree: p.tree, Paths: p.paths, Generation: 1, Skips: []nextwire.RecordRef{}}}, a.budget.RecordBytes)
	if err != nil {
		return nil, nextwire.RecordRef{}, err
	}
	return a.sign(nextwire.AnchorStatement, body)
}

type genesisDataRefs struct{ snapshot, history, coverage nextwire.ObjectID }

func (p *genesisPacks) makeData() (nextwire.SnapshotDigest, genesisDataRefs, error) {
	a := p.a
	var refs genesisDataRefs
	empty := []nextwire.SnapshotCandidate{}
	plain, err := nextwire.EncodeSnapshot(empty, a.budget.Payload)
	if err != nil {
		return nextwire.SnapshotDigest{}, refs, err
	}
	defer clear(plain)
	snap, id, err := a.sealedPack(nextwire.Snapshot, p.key, plain)
	if err != nil {
		return nextwire.SnapshotDigest{}, refs, err
	}
	refs.snapshot = id
	historyPlain, err := artifact.EncodeBounded([]any{[]any{}}, a.budget.Payload.MaxBytes)
	if err != nil {
		return nextwire.SnapshotDigest{}, refs, err
	}
	history, id, err := a.sealedPack(nextwire.HistoryIndex, p.key, historyPlain)
	if err != nil {
		return nextwire.SnapshotDigest{}, refs, err
	}
	refs.history = id
	covPlain, err := nextwire.EncodeCoverageDelta(&nextwire.CoverageDelta{Covered: []nextwire.StatementID{}, Handles: []nextwire.StatementID{}}, a.budget.Payload)
	if err != nil {
		return nextwire.SnapshotDigest{}, refs, err
	}
	p.coverage, refs.coverage, err = a.sealedPack(nextwire.Coverage, p.key, covPlain)
	if err != nil {
		return nextwire.SnapshotDigest{}, refs, err
	}
	p.snapshot = [][]byte{snap, history}
	digest, err := nextwire.SuppliedSnapshotDigest(empty, a.scope, p.key, a.budget.Payload)
	return digest, refs, err
}
