package nexttrust

import (
	"context"
	"encoding/binary"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// These private shapes are used only by the depth-one candidate fixture.
// They implement its actual canonical payload checks and HPKE/age open,
// not general-purpose key-tree/path-index codecs or recovery rules.
type candidateRootTree struct {
	_          struct{} `cbor:",toarray"`
	Generation uint64
	Level      uint64
	Seals      []candidateChildSeal
	MadeBy     nextwire.DeviceID
}
type candidateChildSeal struct {
	_     struct{} `cbor:",toarray"`
	Slot  uint64
	Child nextwire.ObjectID
	Enc   []byte
	CT    []byte
}
type candidateTreeLeaf struct {
	_      struct{} `cbor:",toarray"`
	Index  uint64
	Person nextwire.PersonID
	Public []byte
	Wraps  []candidateSeedWrap
	MadeBy nextwire.DeviceID
}
type candidateSeedWrap struct {
	_      struct{} `cbor:",toarray"`
	Device nextwire.DeviceID
	Wrap   []byte
}

func candidateSeat(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, device nextwire.DeviceID, b CandidateFixtureBudget) (uint64, error) {
	a := t.anchor
	indexWire, err := reader.Get(ctx, &t.anchorRoot, a.body.Keys.Seats, b.MaxPackBytes)
	if err != nil {
		return 0, err
	}
	index, err := checkExactPack(a, a.body.Keys.Seats, nextwire.SeatIndex, indexWire, b.MaxPackBytes)
	if err != nil {
		return 0, err
	}
	refs, err := nextwire.DecodeSeatIndex(index.Payload, b.Payload.MaxBytes)
	if err != nil {
		return 0, err
	}
	i, ok := nextwire.FindSeatPage(refs, device)
	if !ok {
		return 0, artifact.ErrAuthority
	}
	pageWire, err := reader.Get(ctx, &t.anchorRoot, refs[i].Page, b.MaxPackBytes)
	if err != nil {
		return 0, err
	}
	seat, err := CheckSeatLookup(a, device, indexWire, pageWire, b.MaxPackBytes, b.Payload.MaxBytes)
	if err != nil {
		return 0, err
	}
	leaf, ok := seat.Leaf()
	if !ok {
		return 0, artifact.ErrAuthority
	}
	return leaf, nil
}

// A depth-one root has no internal node path pages. Check the actual
// signed index is precisely the empty canonical shape; larger paths
// remain intentionally unsupported by this fixture.
func candidateCheckEmptyPaths(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, b CandidateFixtureBudget) error {
	a := t.anchor
	pack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, a.body.Keys.Paths, nextwire.PathIndex, b.MaxPackBytes)
	if err != nil {
		return err
	}
	var index struct {
		_     struct{} `cbor:",toarray"`
		Upper [][]*nextwire.ObjectID
		Pages []nextwire.ObjectID
	}
	if err := artifact.DecodeBounded(pack.Payload, &index, b.Payload.MaxBytes); err != nil {
		return err
	}
	if index.Upper == nil || index.Pages == nil || len(index.Upper) != 0 || len(index.Pages) != 0 {
		return ErrHandoverUnsupported
	}
	return nil
}

func candidateHPKEInfo(workspace nextwire.WorkspaceID, scope nextwire.ScopeID, generation, level, index, slot uint64) []byte {
	info := append([]byte("enbu.tree.v1"), workspace[:]...)
	info = append(info, scope[:]...)
	for _, n := range []uint64{generation, level, index, slot} {
		info = binary.BigEndian.AppendUint64(info, n)
	}
	return info
}

func candidateReadTree(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, b CandidateFixtureBudget) (*candidateRootTree, error) {
	a := t.anchor
	pack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, a.body.Keys.Tree, nextwire.TreeRoot, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	var root candidateRootTree
	if err = artifact.DecodeBounded(pack.Payload, &root, b.Payload.MaxBytes); err != nil {
		return nil, err
	}
	if root.Generation != a.body.Keys.Generation || root.Level == 0 || root.MadeBy != t.grant.body.Authority {
		return nil, ErrHandoverUnsupported
	}
	if root.Level > 32 || root.Level > b.MaxTreeDepth {
		return nil, nextwire.ErrPayloadBudget
	}
	if err := candidateSealShape(root.Seals); err != nil {
		return nil, err
	}
	switch t.pathMode {
	case CandidateFixturePositionalIndexedPath:
		if err := candidateLoadPositionalIndex(ctx, reader, t, root.Level, b); err != nil {
			return nil, err
		}
	case CandidateFixtureSparseIndexedPath:
		if err := candidateLoadIndex(ctx, reader, t, root.Level, b); err != nil {
			return nil, err
		}
	case CandidateFixtureDirectPath:
		if root.Level != 1 {
			return &root, nil
		}
		if err := candidateCheckEmptyPaths(ctx, reader, t, b); err != nil {
			return nil, err
		}
	default:
		return nil, artifact.ErrInvalid
	}
	return &root, nil
}

// Each path step binds the exact selected seal and its parent coordinates;
// parent public is absent only for the signed root, a sink key.
type candidateTreeStep struct {
	seal                     *candidateChildSeal
	generation, level, index uint64
	public                   []byte
}
type candidateLocatedLeaf struct {
	leaf *candidateTreeLeaf
	path []candidateTreeStep // root to leaf
	wrap []byte
}
type candidateTreeNode struct {
	_          struct{} `cbor:",toarray"`
	Generation uint64
	Level      uint64
	Index      uint64
	Public     []byte
	Seals      []candidateChildSeal
	MadeBy     nextwire.DeviceID
}

func candidateSealShape(seals []candidateChildSeal) error {
	if len(seals) == 0 || len(seals) > 4 {
		return artifact.ErrInvalid
	}
	var slots uint8
	for i := range seals {
		s := &seals[i]
		if s.Slot > 3 || slots&(1<<s.Slot) != 0 || len(s.Enc) == 0 || len(s.CT) == 0 {
			return artifact.ErrInvalid
		}
		slots |= 1 << s.Slot
	}
	return nil
}
func candidateSelectSeal(seals []candidateChildSeal, slot uint64) (*candidateChildSeal, error) {
	for i := range seals {
		if seals[i].Slot == slot {
			return &seals[i], nil
		}
	}
	return nil, ErrReference
}
func candidateFindLeaf(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, root *candidateRootTree, device nextwire.DeviceID, b CandidateFixtureBudget) (*candidateLocatedLeaf, error) {
	i, err := candidateSeat(ctx, reader, t, device, b)
	if err != nil {
		return nil, err
	}
	if root.Level < 32 && i>>(2*root.Level) != 0 {
		return nil, ErrLink
	}
	var hints []candidatePathHint
	switch t.pathMode {
	case CandidateFixtureSparseIndexedPath:
		hints, err = candidatePrefetchHints(ctx, reader, t, root, i, b)
	case CandidateFixturePositionalIndexedPath:
		hints, err = candidateFetchPositionalHints(ctx, reader, t, root, i, b)
	case CandidateFixtureDirectPath:
		// Explicit direct traversal uses authenticated parent seals.
	default:
		return nil, artifact.ErrInvalid
	}
	if err != nil {
		return nil, err
	}
	parent := candidateTreeNode{Generation: root.Generation, Level: root.Level, Index: 0, Seals: root.Seals}
	path := make([]candidateTreeStep, 0, root.Level)
	for parent.Level > 0 {
		level := parent.Level - 1
		slot := (i >> (2 * level)) & 3
		seal, err := candidateSelectSeal(parent.Seals, slot)
		if err != nil {
			return nil, err
		}
		path = append(path, candidateTreeStep{seal: seal, generation: parent.Generation, level: parent.Level, index: parent.Index, public: parent.Public})
		if level == 0 {
			return candidateReadLeaf(ctx, reader, t, path, i, device, b)
		}
		if hints != nil {
			hint := &hints[len(path)-1]
			if hint.id != seal.Child || hint.node.Generation > parent.Generation {
				return nil, ErrReference
			}
			parent = *hint.node
		} else {
			node, err := candidateReadNode(ctx, reader, t, seal.Child, level, i>>(2*level), parent.Generation, b)
			if err != nil {
				return nil, err
			}
			parent = *node
		}
	}
	return nil, ErrReference
}
func candidateReadNode(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, id nextwire.ObjectID, level, index, maxGeneration uint64, b CandidateFixtureBudget) (*candidateTreeNode, error) {
	a := t.anchor
	pack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, id, nextwire.TreeNode, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	return candidateDecodeTreeNode(pack, t, level, index, maxGeneration, b)
}
func candidateDecodeTreeNode(pack *nextwire.Pack, t *candidateInitialTrust, level, index, maxGeneration uint64, b CandidateFixtureBudget) (*candidateTreeNode, error) {
	var node candidateTreeNode
	if err := artifact.DecodeBounded(pack.Payload, &node, b.Payload.MaxBytes); err != nil {
		return nil, err
	}
	if node.Level != level || node.Index != index || node.Generation > maxGeneration || len(node.Public) == 0 || node.MadeBy != t.grant.body.Authority {
		return nil, ErrLink
	}
	if err := candidateSealShape(node.Seals); err != nil {
		return nil, err
	}
	return &node, nil
}
func candidateReadLeaf(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, path []candidateTreeStep, index uint64, device nextwire.DeviceID, b CandidateFixtureBudget) (*candidateLocatedLeaf, error) {
	leaf, err := candidateReadLeafObject(ctx, reader, t, path[len(path)-1].seal.Child, index, b)
	if err != nil {
		return nil, err
	}
	for i := range leaf.Wraps {
		if leaf.Wraps[i].Device == device {
			return &candidateLocatedLeaf{leaf: leaf, path: path, wrap: leaf.Wraps[i].Wrap}, nil
		}
	}
	return nil, artifact.ErrAuthority
}
func candidateReadLeafObject(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, id nextwire.ObjectID, index uint64, b CandidateFixtureBudget) (*candidateTreeLeaf, error) {
	a := t.anchor
	pack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, id, nextwire.TreeLeaf, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	var leaf candidateTreeLeaf
	if err = artifact.DecodeBounded(pack.Payload, &leaf, b.Payload.MaxBytes); err != nil {
		return nil, err
	}
	if leaf.Index != index || leaf.MadeBy != t.grant.body.Authority || len(leaf.Wraps) == 0 || len(leaf.Public) == 0 {
		return nil, ErrLink
	}
	seen := make(map[nextwire.DeviceID]bool, len(leaf.Wraps))
	for i := range leaf.Wraps {
		w := &leaf.Wraps[i]
		if seen[w.Device] || len(w.Wrap) == 0 {
			return nil, artifact.ErrInvalid
		}
		seen[w.Device] = true
	}
	return &leaf, nil
}
