package nexttrust

import (
	"context"
	"crypto/hpke"
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

var errCandidateTreePruned = errors.New("candidate tree changed branch is empty")

func (e *candidateTreePathEditor) editChildren(ctx context.Context, parent *candidateTreeNode) ([]candidateTreeAuthorChild, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if parent.Level == 0 || parent.Level > 32 {
		return nil, artifact.ErrInvalid
	}
	target := (e.edit.slot >> (2 * (parent.Level - 1))) & 3
	children := make([]candidateTreeAuthorChild, 0, 4)
	found := false
	for i := range parent.Seals {
		seal := &parent.Seals[i]
		if seal.Slot == target {
			found = true
			changed, err := e.editTarget(ctx, parent, seal)
			if errors.Is(err, errCandidateTreePruned) {
				continue
			}
			if err != nil {
				return nil, err
			}
			children = append(children, *changed)
			continue
		}
		child, err := e.readRetained(ctx, parent, seal)
		if err != nil {
			return nil, err
		}
		children = append(children, *child)
	}
	if !found {
		if e.edit.add == nil || e.edit.remove != (nextwire.ObjectID{}) {
			return nil, ErrReference
		}
		index, err := candidateTreeChildIndex(parent.Index, target)
		if err != nil {
			return nil, err
		}
		changed, err := e.emptyPath(ctx, parent.Level-1, index)
		if err != nil {
			return nil, err
		}
		children = append(children, *changed)
	}
	return children, nil
}
func candidateTreeChildIndex(parent, slot uint64) (uint64, error) {
	if slot > 3 || parent > (^uint64(0)-slot)/4 {
		return 0, ErrLink
	}
	return parent*4 + slot, nil
}
func (e *candidateTreePathEditor) editTarget(ctx context.Context, parent *candidateTreeNode, seal *candidateChildSeal) (*candidateTreeAuthorChild, error) {
	level := parent.Level - 1
	index, err := candidateTreeChildIndex(parent.Index, seal.Slot)
	if err != nil {
		return nil, err
	}
	if level == 0 {
		return e.editLeafTarget(ctx, seal, index)
	}

	e.plan.reads++
	node, err := candidateReadNode(ctx, e.reader, e.trust, seal.Child, level, index, parent.Generation, e.budget)
	if err != nil {
		return nil, err
	}
	children, err := e.editChildren(ctx, node)
	if err != nil {
		return nil, err
	}
	if len(children) == 0 {
		return nil, errCandidateTreePruned
	}
	return e.sealNode(ctx, children, level, index)
}
func (e *candidateTreePathEditor) readRetained(ctx context.Context, parent *candidateTreeNode, seal *candidateChildSeal) (*candidateTreeAuthorChild, error) {
	level := parent.Level - 1
	index, err := candidateTreeChildIndex(parent.Index, seal.Slot)
	if err != nil {
		return nil, err
	}
	var public []byte
	e.plan.reads++
	if level == 0 {
		leaf, err := candidateReadLeafObject(ctx, e.reader, e.trust, seal.Child, index, e.budget)
		if err != nil {
			return nil, err
		}
		public = leaf.Public
	} else {
		node, err := candidateReadNode(ctx, e.reader, e.trust, seal.Child, level, index, parent.Generation, e.budget)
		if err != nil {
			return nil, err
		}
		public = node.Public
	}
	pub, err := hpke.MLKEM768X25519().NewPublicKey(public)
	if err != nil {
		return nil, err
	}
	e.retained[seal.Child] = true
	return &candidateTreeAuthorChild{slot: seal.Slot, id: seal.Child, pub: pub}, nil
}
func (e *candidateTreePathEditor) emptyPath(ctx context.Context, level, index uint64) (*candidateTreeAuthorChild, error) {
	if level == 0 {
		if e.edit.add == nil || index != e.edit.slot {
			return nil, ErrReference
		}
		child := *e.edit.add
		child.slot = index & 3
		return &child, nil
	}
	target := (e.edit.slot >> (2 * (level - 1))) & 3
	childIndex, err := candidateTreeChildIndex(index, target)
	if err != nil {
		return nil, err
	}
	child, err := e.emptyPath(ctx, level-1, childIndex)
	if err != nil {
		return nil, err
	}
	return e.sealNode(ctx, []candidateTreeAuthorChild{*child}, level, index)
}
func (e *candidateTreePathEditor) growRoot(ctx context.Context, old *candidateTreeNode, depth uint64) ([]candidateTreeAuthorChild, error) {
	if e.edit.add == nil || depth <= old.Level || old.Index != 0 {
		return nil, ErrReference
	}
	children := make([]candidateTreeAuthorChild, 0, len(old.Seals))
	for i := range old.Seals {
		child, err := e.readRetained(ctx, old, &old.Seals[i])
		if err != nil {
			return nil, err
		}
		children = append(children, *child)
	}
	// The old root is a sink without its own public key. Promote its
	// children under a fresh internal node before binding it into the
	// larger root; never reinterpret the old sink as a reusable key.
	left, err := e.sealNode(ctx, children, old.Level, 0)
	if err != nil {
		return nil, err
	}
	for level := old.Level + 1; level < depth; level++ {
		left, err = e.sealNode(ctx, []candidateTreeAuthorChild{*left}, level, 0)
		if err != nil {
			return nil, err
		}
	}
	slot := (e.edit.slot >> (2 * (depth - 1))) & 3
	if slot == 0 {
		return nil, ErrLink
	}
	right, err := e.emptyPath(ctx, depth-1, slot)
	if err != nil {
		return nil, err
	}
	return []candidateTreeAuthorChild{*left, *right}, nil
}

// Verify only the exact introduced root bytes here; callers need the
// separate actual new seat/roster and authorized retained owners to
// verify recipient acceptance.
func candidateTreeEditedRoot(plan *candidateTreePathPlan, workspace nextwire.WorkspaceID, scope nextwire.ScopeID, limit int) (*candidateRootTree, error) {
	if plan == nil || len(plan.introduced) == 0 {
		return nil, artifact.ErrInvalid
	}
	raw := plan.introduced[len(plan.introduced)-1]
	p, id, err := nextwire.DecodePack(raw, limit)
	if err != nil {
		return nil, err
	}
	if id != plan.root || p.Content != nextwire.TreeRoot || p.Workspace != workspace || p.Scope != scope {
		return nil, ErrReference
	}
	var root candidateRootTree
	if err = artifact.DecodeBounded(p.Payload, &root, limit); err != nil {
		return nil, err
	}
	if root.Level != plan.depth || candidateSealShape(root.Seals) != nil {
		return nil, ErrLink
	}
	return &root, nil
}

func (e *candidateTreePathEditor) editLeafTarget(ctx context.Context, seal *candidateChildSeal, index uint64) (*candidateTreeAuthorChild, error) {
	if e.edit.remove == (nextwire.ObjectID{}) || seal.Child != e.edit.remove || index != e.edit.slot {
		return nil, ErrCandidateMembershipTransition
	}
	// Verify the removed/replaced exact leaf's rooted bytes; the
	// existing person's private identity is not needed by the author.
	e.plan.reads++
	old, err := candidateReadLeafObject(ctx, e.reader, e.trust, seal.Child, index, e.budget)
	if err != nil {
		return nil, err
	}
	if e.edit.add == nil {
		return nil, errCandidateTreePruned
	}
	if err = candidateCheckReplacementLeaf(e.edit, old, e.budget); err != nil {
		return nil, err
	}
	return e.edit.add, nil
}
