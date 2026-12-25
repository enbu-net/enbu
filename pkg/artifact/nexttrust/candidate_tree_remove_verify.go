package nexttrust

import (
	"bytes"
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type candidateTreeRemoval struct {
	slot   uint64
	person nextwire.PersonID
	device nextwire.DeviceID
	leaf   nextwire.ObjectID
}
type candidateTreeRemovalVerifier struct {
	reader     candidateObjectReader
	old, next  *candidateAuthenticatedScope
	target     candidateTreeRemoval
	budget     CandidateFixtureBudget
	introduced []nextwire.ObjectID
}

// Compare the exact changed path and retained sibling IDs, including
// pruning only a branch whose verified old path has no other leaf.
// This is not an exhaustive current unrelated subtree availability audit.
func candidateVerifyTreeRemoval(ctx context.Context, reader candidateObjectReader, old, next *candidateAuthenticatedScope, target candidateTreeRemoval, b CandidateFixtureBudget) ([]nextwire.ObjectID, error) {
	if old == nil || next == nil || old.root == nil || next.root == nil {
		return nil, artifact.ErrInvalid
	}
	if old.root.Generation == ^uint64(0) || next.root.Generation != old.root.Generation+1 || bytes.Equal(old.key, next.key) || next.root.Level != old.root.Level || next.root.Level > b.MaxTreeDepth {
		return nil, ErrCandidateMembershipTransition
	}
	v := &candidateTreeRemovalVerifier{reader: reader, old: old, next: next, target: target, budget: b, introduced: []nextwire.ObjectID{next.trust.anchor.body.Keys.Tree}}
	before := &candidateTreeNode{Generation: old.root.Generation, Level: old.root.Level, Index: 0, Seals: old.root.Seals}
	after := &candidateTreeNode{Generation: next.root.Generation, Level: next.root.Level, Index: 0, Seals: next.root.Seals}
	if err := v.changedPath(ctx, before, after); err != nil {
		return nil, err
	}
	return v.introduced, nil
}
func (v *candidateTreeRemovalVerifier) changedPath(ctx context.Context, old, next *candidateTreeNode) error {
	if old.Level != next.Level || old.Index != next.Index || next.Generation != v.next.root.Generation || old.Level == 0 || len(old.Public) > 0 && bytes.Equal(old.Public, next.Public) {
		return ErrLink
	}
	target := (v.target.slot >> (2 * (old.Level - 1))) & 3
	prior := candidateOptionalTreeSeal(old.Seals, target)
	changed := candidateOptionalTreeSeal(next.Seals, target)
	if prior == nil {
		return ErrReference
	}
	want := len(old.Seals)
	if changed == nil {
		want--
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
		if changed != nil {
			return ErrCandidateMembershipTransition
		}
		return v.oldLeaf(ctx, prior.Child, index)
	}
	before, err := candidateReadNode(ctx, v.reader, v.old.trust, prior.Child, level, index, old.Generation, v.budget)
	if err != nil {
		return err
	}
	if changed == nil {
		return v.singleton(ctx, before)
	}
	if changed.Child == prior.Child {
		return ErrCandidateMembershipTransition
	}
	after, err := candidateReadNode(ctx, v.reader, v.next.trust, changed.Child, level, index, next.Generation, v.budget)
	if err != nil {
		return err
	}
	v.introduced = append(v.introduced, changed.Child)
	return v.changedPath(ctx, before, after)
}
func (v *candidateTreeRemovalVerifier) singleton(ctx context.Context, n *candidateTreeNode) error {
	if n.Level == 0 || len(n.Seals) != 1 {
		return ErrCandidateMembershipTransition
	}
	target := (v.target.slot >> (2 * (n.Level - 1))) & 3
	seal := &n.Seals[0]
	if seal.Slot != target {
		return ErrLink
	}
	index, err := candidateTreeChildIndex(n.Index, target)
	if err != nil {
		return err
	}
	if n.Level == 1 {
		return v.oldLeaf(ctx, seal.Child, index)
	}
	child, err := candidateReadNode(ctx, v.reader, v.old.trust, seal.Child, n.Level-1, index, n.Generation, v.budget)
	if err != nil {
		return err
	}
	return v.singleton(ctx, child)
}
func (v *candidateTreeRemovalVerifier) oldLeaf(ctx context.Context, id nextwire.ObjectID, index uint64) error {
	if id != v.target.leaf || index != v.target.slot {
		return ErrReference
	}
	leaf, err := candidateReadLeafObject(ctx, v.reader, v.old.trust, id, index, v.budget)
	if err != nil {
		return err
	}
	if leaf.Person != v.target.person || len(leaf.Wraps) != 1 || leaf.Wraps[0].Device != v.target.device {
		return ErrCandidateMembershipTransition
	}
	return nil
}
