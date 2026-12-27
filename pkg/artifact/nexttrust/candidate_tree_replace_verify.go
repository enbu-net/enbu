package nexttrust

import (
	"bytes"
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type candidateTreeReplacement struct {
	slot          uint64
	person        nextwire.PersonID
	oldLeaf       nextwire.ObjectID
	before, after []nextwire.DeviceID
}
type candidateTreeReplacementVerifier struct {
	reader    candidateObjectReader
	old, next *candidateAuthenticatedScope
	target    candidateTreeReplacement
	budget    CandidateFixtureBudget
}

func candidateVerifyTreeReplacement(ctx context.Context, reader candidateObjectReader, old, next *candidateAuthenticatedScope, target candidateTreeReplacement, b CandidateFixtureBudget) error {
	if old == nil || next == nil || old.root == nil || next.root == nil || len(target.before) == 0 || len(target.after) == 0 {
		return artifact.ErrInvalid
	}
	if old.root.Generation == ^uint64(0) || next.root.Generation != old.root.Generation+1 || old.root.Level != next.root.Level || next.root.Level > b.MaxTreeDepth || bytes.Equal(old.key, next.key) {
		return ErrCandidateMembershipTransition
	}
	v := &candidateTreeReplacementVerifier{reader: reader, old: old, next: next, target: target, budget: b}
	before := &candidateTreeNode{Generation: old.root.Generation, Level: old.root.Level, Index: 0, Seals: old.root.Seals}
	after := &candidateTreeNode{Generation: next.root.Generation, Level: next.root.Level, Index: 0, Seals: next.root.Seals}
	return v.changed(ctx, before, after)
}
func (v *candidateTreeReplacementVerifier) changed(ctx context.Context, old, next *candidateTreeNode) error {
	if old.Level == 0 || old.Level != next.Level || old.Index != next.Index || next.Generation != v.next.root.Generation || len(old.Seals) != len(next.Seals) || len(old.Public) > 0 && bytes.Equal(old.Public, next.Public) {
		return ErrLink
	}
	target := (v.target.slot >> (2 * (old.Level - 1))) & 3
	before := candidateOptionalTreeSeal(old.Seals, target)
	after := candidateOptionalTreeSeal(next.Seals, target)
	if before == nil || after == nil || before.Child == after.Child {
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
		return v.leaves(ctx, before.Child, after.Child, index)
	}
	a, err := candidateReadNode(ctx, v.reader, v.old.trust, before.Child, level, index, old.Generation, v.budget)
	if err != nil {
		return err
	}
	c, err := candidateReadNode(ctx, v.reader, v.next.trust, after.Child, level, index, next.Generation, v.budget)
	if err != nil {
		return err
	}
	return v.changed(ctx, a, c)
}
func (v *candidateTreeReplacementVerifier) leaves(ctx context.Context, before, after nextwire.ObjectID, index uint64) error {
	if before != v.target.oldLeaf || index != v.target.slot {
		return ErrReference
	}
	a, err := candidateReadLeafObject(ctx, v.reader, v.old.trust, before, index, v.budget)
	if err != nil {
		return err
	}
	c, err := candidateReadLeafObject(ctx, v.reader, v.next.trust, after, index, v.budget)
	if err != nil {
		return err
	}
	if a.Person != v.target.person || c.Person != v.target.person || bytes.Equal(a.Public, c.Public) || !candidateExactLeafDevices(a, v.target.before) || !candidateExactLeafDevices(c, v.target.after) {
		return ErrCandidateMembershipTransition
	}
	return nil
}
func candidateExactLeafDevices(leaf *candidateTreeLeaf, expected []nextwire.DeviceID) bool {
	if len(leaf.Wraps) != len(expected) {
		return false
	}
	seen := make(map[nextwire.DeviceID]bool, len(expected))
	for _, id := range expected {
		if seen[id] {
			return false
		}
		seen[id] = true
	}
	for _, wrap := range leaf.Wraps {
		if !seen[wrap.Device] {
			return false
		}
		delete(seen, wrap.Device)
	}
	return len(seen) == 0
}
