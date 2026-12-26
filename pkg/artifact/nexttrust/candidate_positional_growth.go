package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type candidateGrowthPage struct {
	ordinal uint64
	rows    nextwire.PathPagePayload
}

// A single growth at the full old tree boundary is the only supported
// positional projection. No missing ordinal is silently filled.
func candidateGrowthBoundary(index *nextwire.PathIndexPayload, oldDepth, slot uint64, b nextwire.PayloadBudget) error {
	if oldDepth == 0 || oldDepth >= 32 || slot != candidateWidth(oldDepth) || index == nil {
		return ErrHandoverUnsupported
	}
	if _, err := nextwire.EncodePathIndex(index, oldDepth, b); err != nil {
		return err
	}
	if uint64(len(index.Pages)) != max(uint64(1), slot/64) {
		return ErrHandoverUnsupported
	}
	return nil
}

// candidatePromoteShallowPage returns the old positional rows under the
// promoted node. Prior verified root identity is checked before copying.
func candidatePromoteShallowPage(prior nextwire.PathPagePayload, oldRoot, promoted nextwire.ObjectID, depth uint64, b nextwire.PayloadBudget) (nextwire.PathPagePayload, error) {
	if _, err := nextwire.EncodePathPage(prior, depth, b); err != nil {
		return nil, err
	}
	if len(prior[0]) != 1 || prior[0][0] == nil || *prior[0][0] != oldRoot {
		return nil, ErrReference
	}
	old := candidateClonePathRows(prior)
	old[0][0] = &promoted
	return old, nil
}

func candidateGrowthRows(index *nextwire.PathIndexPayload, prior nextwire.PathPagePayload, oldRoot, root, promoted nextwire.ObjectID, depth, slot uint64, b nextwire.PayloadBudget) (*nextwire.PathIndexPayload, []candidateGrowthPage, nextwire.PathPagePayload, error) {
	next := &nextwire.PathIndexPayload{Upper: candidateClonePathRows(index.Upper), Pages: slices.Clone(index.Pages)}
	var pages []candidateGrowthPage
	if depth <= 3 {
		old, err := candidatePromoteShallowPage(prior, oldRoot, promoted, depth, b)
		if err != nil {
			return nil, nil, nil, err
		}
		if depth < 3 {
			return next, pages, append(nextwire.PathPagePayload{{&root}}, old...), nil
		}
		pages = append(pages, candidateGrowthPage{0, old})
	} else {
		if prior != nil {
			return nil, nil, nil, ErrReference
		}
		next.Upper = append([][]*nextwire.ObjectID{{&promoted}}, next.Upper...)
	}
	if slot/64 != uint64(len(next.Pages)) {
		return nil, nil, nil, ErrReference
	}
	if len(next.Pages) >= b.MaxItems {
		return nil, nil, nil, nextwire.ErrPayloadBudget
	}
	next.Pages = append(next.Pages, nextwire.ObjectID{})
	target := make(nextwire.PathPagePayload, depth+1-candidateSubRoot(depth+1))
	for i := range target {
		target[i] = []*nextwire.ObjectID{}
	}
	return next, pages, target, nil
}

func candidateProjectGrowth(index *nextwire.PathIndexPayload, prior nextwire.PathPagePayload, oldRoot, root, promoted nextwire.ObjectID, depth, slot uint64, ids []nextwire.ObjectID, b nextwire.PayloadBudget) (*nextwire.PathIndexPayload, []candidateGrowthPage, error) {
	if err := candidateGrowthBoundary(index, depth, slot, b); err != nil {
		return nil, nil, err
	}
	if uint64(len(ids)) != depth || b.MaxItems < 1 {
		return nil, nil, artifact.ErrInvalid
	}
	next, pages, target, err := candidateGrowthRows(index, prior, oldRoot, root, promoted, depth, slot, b)
	if err != nil {
		return nil, nil, err
	}
	nextDepth := depth + 1
	sub := candidateSubRoot(nextDepth)
	for i, id := range ids {
		layer := uint64(i) + 1
		global := slot >> (2 * (nextDepth - layer))
		if layer < sub {
			if err := candidateSetPathRow(&next.Upper[layer-1], global, id, b.MaxItems); err != nil {
				return nil, nil, err
			}
		} else {
			if err := candidateSetPathRow(&target[layer-sub], global%candidateWidth(layer-sub), id, b.MaxItems); err != nil {
				return nil, nil, err
			}
		}
	}
	pages = append(pages, candidateGrowthPage{slot / 64, target})
	return next, pages, nil
}

func candidateGrowthNode(s *candidateAuthenticatedScope, raw []byte, depth uint64, b CandidateFixtureBudget) (*candidateTreeNode, nextwire.ObjectID, error) {
	p, id, err := nextwire.DecodePack(raw, b.MaxPackBytes)
	if err != nil {
		return nil, id, err
	}
	a := s.trust.anchor.body
	if p.Workspace != a.Workspace || p.Scope != a.Scope {
		return nil, id, ErrReference
	}
	if p.Content != nextwire.TreeNode {
		return nil, id, nil
	}
	var node candidateTreeNode
	if err = artifact.DecodeBounded(p.Payload, &node, b.Payload.MaxBytes); err != nil {
		return nil, id, err
	}
	if node.Level == 0 || node.Level >= depth || node.Generation != s.root.Generation+1 || node.MadeBy != s.trust.grant.body.Authority {
		return nil, id, ErrLink
	}
	return &node, id, nil
}

func candidateAuthoredGrowthIDs(s *candidateAuthenticatedScope, tree *candidateTreePathPlan, slot uint64, b CandidateFixtureBudget) ([]nextwire.ObjectID, nextwire.ObjectID, error) {
	var promoted nextwire.ObjectID
	if tree.depth != s.root.Level+1 || s.root.Level == 0 || s.root.Level >= 32 || slot != candidateWidth(s.root.Level) {
		return nil, promoted, ErrHandoverUnsupported
	}
	ids := make([]nextwire.ObjectID, tree.depth-1)
	seen := make([]bool, len(ids))
	found := false
	for _, raw := range tree.introduced {
		node, id, err := candidateGrowthNode(s, raw, tree.depth, b)
		if err != nil {
			return nil, promoted, err
		}
		if node == nil {
			continue
		}
		if node.Level == s.root.Level && node.Index == 0 {
			if found {
				return nil, promoted, ErrReference
			}
			found = true
			promoted = id
			continue
		}
		if node.Index != slot>>(2*node.Level) {
			return nil, promoted, ErrLink
		}
		i := tree.depth - node.Level - 1
		if seen[i] {
			return nil, promoted, ErrReference
		}
		seen[i] = true
		ids[i] = id
	}
	if !found || slices.Contains(seen, false) {
		return nil, promoted, ErrReference
	}
	return ids, promoted, nil
}

func candidateGrowthPacks(ctx context.Context, r candidateObjectReader, s *candidateAuthenticatedScope, root, promoted nextwire.ObjectID, slot uint64, ids []nextwire.ObjectID, b CandidateFixtureBudget) ([][]byte, nextwire.ObjectID, error) {
	depth := s.root.Level
	index := s.trust.positionalIndex
	if err := candidateGrowthBoundary(index, depth, slot, b.Payload); err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	count, err := candidateDensePathCount(s.membership)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	if count != uint64(len(index.Pages)) {
		return nil, nextwire.ObjectID{}, ErrReference
	}
	var prior nextwire.PathPagePayload
	if depth <= 3 {
		prior, err = candidatePriorPositionalPage(ctx, r, s, 0, b)
		if err != nil {
			return nil, nextwire.ObjectID{}, err
		}
	}
	projected, pages, err := candidateProjectGrowth(index, prior, s.trust.anchor.body.Keys.Tree, root, promoted, depth, slot, ids, b.Payload)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	a := s.trust.anchor.body
	out := make([][]byte, 0, len(pages)+1)
	for _, page := range pages {
		plain, err := nextwire.EncodePathPage(page.rows, depth+1, b.Payload)
		if err != nil {
			return nil, nextwire.ObjectID{}, err
		}
		raw, id, err := nextwire.EncodePack(a.Workspace, a.Scope, nextwire.PathPage, plain, b.MaxPackBytes)
		if err != nil {
			return nil, nextwire.ObjectID{}, err
		}
		projected.Pages[page.ordinal] = id
		out = append(out, raw)
	}
	plain, err := nextwire.EncodePathIndex(projected, depth+1, b.Payload)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	raw, id, err := nextwire.EncodePack(a.Workspace, a.Scope, nextwire.PathIndex, plain, b.MaxPackBytes)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	return append(out, raw), id, nil
}
