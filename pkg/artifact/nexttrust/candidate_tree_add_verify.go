package nexttrust

import (
	"bytes"
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type candidateTreeAddition struct {
	slot   uint64
	person nextwire.PersonID
	device nextwire.DeviceID
}
type candidateTreeAdditionVerifier struct {
	reader    candidateObjectReader
	old, next *candidateAuthenticatedScope
	target    candidateTreeAddition
	budget    CandidateFixtureBudget
}

// Verify exact unchanged sibling references and only the selected new
// path. The other subtrees' complete availability is deliberately not
// implied by this path-shape proof.
func candidateVerifyTreeAddition(ctx context.Context, reader candidateObjectReader, old, next *candidateAuthenticatedScope, target candidateTreeAddition, b CandidateFixtureBudget) error {
	if old == nil || next == nil || old.root == nil || next.root == nil {
		return artifact.ErrInvalid
	}
	if old.root.Generation == ^uint64(0) || next.root.Generation != old.root.Generation+1 || bytes.Equal(old.key, next.key) {
		return ErrCandidateMembershipTransition
	}
	depth := uint64(1)
	for rest := target.slot >> 2; rest != 0; rest >>= 2 {
		depth++
	}
	depth = max(depth, old.root.Level)
	if next.root.Level != depth || depth > b.MaxTreeDepth {
		return ErrLink
	}
	v := &candidateTreeAdditionVerifier{reader: reader, old: old, next: next, target: target, budget: b}
	before := &candidateTreeNode{Generation: old.root.Generation, Level: old.root.Level, Index: 0, Seals: old.root.Seals}
	after := &candidateTreeNode{Generation: next.root.Generation, Level: next.root.Level, Index: 0, Seals: next.root.Seals}
	if depth > before.Level {
		return v.growth(ctx, before, after)
	}
	return v.changedPath(ctx, before, after)
}
func (v *candidateTreeAdditionVerifier) changedPath(ctx context.Context, old, next *candidateTreeNode) error {
	if old.Level != next.Level || old.Index != next.Index || next.Generation != v.next.root.Generation || old.Level == 0 || len(old.Public) > 0 && bytes.Equal(old.Public, next.Public) {
		return ErrLink
	}
	target := (v.target.slot >> (2 * (old.Level - 1))) & 3
	before := candidateOptionalTreeSeal(old.Seals, target)
	after := candidateOptionalTreeSeal(next.Seals, target)
	if after == nil {
		return ErrReference
	}
	want := len(old.Seals)
	if before == nil {
		want++
	}
	if len(next.Seals) != want {
		return ErrCandidateMembershipTransition
	}
	for _, s := range old.Seals {
		if s.Slot == target {
			continue
		}
		same := candidateOptionalTreeSeal(next.Seals, s.Slot)
		if same == nil || same.Child != s.Child {
			return ErrCandidateMembershipTransition
		}
	}
	index, err := candidateTreeChildIndex(old.Index, target)
	if err != nil {
		return err
	}
	level := old.Level - 1
	if level == 0 {
		if before != nil {
			return ErrCandidateMembershipTransition
		}
		return v.leaf(ctx, after.Child, index)
	}
	nextNode, err := v.newNode(ctx, after.Child, level, index)
	if err != nil {
		return err
	}
	if before == nil {
		return v.newChain(ctx, nextNode)
	}
	oldNode, err := candidateReadNode(ctx, v.reader, v.old.trust, before.Child, level, index, old.Generation, v.budget)
	if err != nil {
		return err
	}
	if before.Child == after.Child {
		return ErrCandidateMembershipTransition
	}
	return v.changedPath(ctx, oldNode, nextNode)
}
func candidateOptionalTreeSeal(seals []candidateChildSeal, slot uint64) *candidateChildSeal {
	for i := range seals {
		if seals[i].Slot == slot {
			return &seals[i]
		}
	}
	return nil
}
func (v *candidateTreeAdditionVerifier) newNode(ctx context.Context, id nextwire.ObjectID, level, index uint64) (*candidateTreeNode, error) {
	n, err := candidateReadNode(ctx, v.reader, v.next.trust, id, level, index, v.next.root.Generation, v.budget)
	if err != nil {
		return nil, err
	}
	if n.Generation != v.next.root.Generation {
		return nil, ErrCandidateMembershipTransition
	}
	return n, nil
}
func (v *candidateTreeAdditionVerifier) newChain(ctx context.Context, node *candidateTreeNode) error {
	if node.Level == 0 || len(node.Seals) != 1 {
		return ErrReference
	}
	target := (v.target.slot >> (2 * (node.Level - 1))) & 3
	seal := &node.Seals[0]
	if seal.Slot != target {
		return ErrLink
	}
	index, err := candidateTreeChildIndex(node.Index, target)
	if err != nil {
		return err
	}
	if node.Level == 1 {
		return v.leaf(ctx, seal.Child, index)
	}
	child, err := v.newNode(ctx, seal.Child, node.Level-1, index)
	if err != nil {
		return err
	}
	return v.newChain(ctx, child)
}
func (v *candidateTreeAdditionVerifier) leaf(ctx context.Context, id nextwire.ObjectID, index uint64) error {
	if index != v.target.slot {
		return ErrLink
	}
	leaf, err := candidateReadLeafObject(ctx, v.reader, v.next.trust, id, index, v.budget)
	if err != nil {
		return err
	}
	if leaf.Person != v.target.person || len(leaf.Wraps) != 1 || leaf.Wraps[0].Device != v.target.device {
		return ErrCandidateMembershipTransition
	}
	return nil
}
func (v *candidateTreeAdditionVerifier) growth(ctx context.Context, before, after *candidateTreeNode) error {
	if len(after.Seals) != 2 || after.Level <= before.Level {
		return ErrHandoverUnsupported
	}
	target := (v.target.slot >> (2 * (after.Level - 1))) & 3
	if target == 0 {
		return ErrLink
	}
	left, right := candidateOptionalTreeSeal(after.Seals, 0), candidateOptionalTreeSeal(after.Seals, target)
	if left == nil || right == nil {
		return ErrReference
	}
	node, err := v.newNode(ctx, left.Child, after.Level-1, 0)
	if err != nil {
		return err
	}
	for node.Level > before.Level {
		if len(node.Seals) != 1 || node.Seals[0].Slot != 0 {
			return ErrReference
		}
		node, err = v.newNode(ctx, node.Seals[0].Child, node.Level-1, 0)
		if err != nil {
			return err
		}
	}
	if len(node.Seals) != len(before.Seals) {
		return ErrCandidateMembershipTransition
	}
	for _, s := range before.Seals {
		found := candidateOptionalTreeSeal(node.Seals, s.Slot)
		if found == nil || found.Child != s.Child {
			return ErrCandidateMembershipTransition
		}
	}
	branch, err := v.newNode(ctx, right.Child, after.Level-1, target)
	if err != nil {
		return err
	}
	return v.newChain(ctx, branch)
}
