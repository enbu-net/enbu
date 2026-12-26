package nexttrust

import (
	"context"
	"math"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// A complete authenticated roster is the source of this dense-subtree
// proof. Its initial page cardinality was computed during bootstrap;
// only the bounded subsequently verified additions are considered here.
func candidateDensePathCount(m *candidateRosterMembership) (uint64, error) {
	if m == nil {
		return 0, artifact.ErrInvalid
	}
	base, ok := m.initial.DensePathPageCount()
	if !ok || base == 0 {
		return 0, ErrHandoverUnsupported
	}
	ordinals := make(map[uint64]bool)
	top := base
	for leaf := range m.addedLeaves {
		ordinal := leaf / 64
		if ordinal >= base {
			ordinals[ordinal] = true
			top = max(top, ordinal+1)
		}
	}
	if top-base != uint64(len(ordinals)) {
		return 0, ErrHandoverUnsupported
	}
	return top, nil
}

func candidateClonePathRows(rows [][]*nextwire.ObjectID) [][]*nextwire.ObjectID {
	out := make([][]*nextwire.ObjectID, len(rows))
	for i, row := range rows {
		out[i] = slices.Clone(row)
	}
	return out
}
func candidateSetPathRow(row *[]*nextwire.ObjectID, pos uint64, id nextwire.ObjectID, maxItems int) error {
	if maxItems < 1 || pos >= uint64(maxItems) || pos >= math.MaxInt {
		return nextwire.ErrPayloadBudget
	}
	if pos >= uint64(len(*row)) {
		*row = append(*row, make([]*nextwire.ObjectID, int(pos)+1-len(*row))...)
	}
	(*row)[pos] = &id
	return nil
}

// Project the same-depth changed path only. The previous authenticated
// index and its selected exact page supply every unchanged reference.
// Appending precisely the next occupied page is permitted; ordinal
// gaps and changes in tree depth deliberately require a separate proof.
func candidateProjectPositional(index *nextwire.PathIndexPayload, prior nextwire.PathPagePayload, root nextwire.ObjectID, depth, slot uint64, ids []nextwire.ObjectID, b nextwire.PayloadBudget) (*nextwire.PathIndexPayload, nextwire.PathPagePayload, error) {
	if index == nil || depth == 0 || depth > 32 || len(ids) != int(depth-1) {
		return nil, nil, artifact.ErrInvalid
	}
	sub := candidateSubRoot(depth)
	upper := uint64(0)
	if sub > 1 {
		upper = sub - 1
	}
	if index.Pages == nil || index.Upper == nil || uint64(len(index.Upper)) != upper || (depth < 32 && slot>>(2*depth) != 0) {
		return nil, nil, artifact.ErrInvalid
	}
	ordinal := slot / 64
	if ordinal > uint64(len(index.Pages)) {
		return nil, nil, ErrHandoverUnsupported
	}
	next := &nextwire.PathIndexPayload{Upper: candidateClonePathRows(index.Upper), Pages: slices.Clone(index.Pages)}
	var page nextwire.PathPagePayload
	if ordinal == uint64(len(index.Pages)) {
		if prior != nil {
			return nil, nil, ErrReference
		}
		next.Pages = append(next.Pages, nextwire.ObjectID{})
		page = make(nextwire.PathPagePayload, depth-sub)
		for i := range page {
			page[i] = []*nextwire.ObjectID{}
		}
	} else {
		if prior == nil || uint64(len(prior)) != depth-sub {
			return nil, nil, ErrReference
		}
		page = candidateClonePathRows(prior)
	}
	if sub == 0 {
		if err := candidateSetPathRow(&page[0], 0, root, b.MaxItems); err != nil {
			return nil, nil, err
		}
	}
	for i, id := range ids {
		layer := uint64(i) + 1
		global := slot >> (2 * (depth - layer))
		var row *[]*nextwire.ObjectID
		var pos uint64
		if layer < sub {
			row = &next.Upper[layer-1]
			pos = global
		} else {
			row = &page[layer-sub]
			pos = global % candidateWidth(layer-sub)
		}
		if err := candidateSetPathRow(row, pos, id, b.MaxItems); err != nil {
			return nil, nil, err
		}
	}
	return next, page, nil
}

func candidatePriorPositionalPage(ctx context.Context, r candidateObjectReader, s *candidateAuthenticatedScope, slot uint64, b CandidateFixtureBudget) (nextwire.PathPagePayload, error) {
	count, err := candidateDensePathCount(s.membership)
	if err != nil {
		return nil, err
	}
	index := s.trust.positionalIndex
	if index == nil || uint64(len(index.Pages)) != count {
		return nil, ErrReference
	}
	ordinal := slot / 64
	if ordinal > count {
		return nil, ErrHandoverUnsupported
	}
	if ordinal == count {
		return nil, nil
	}
	pack, err := candidateFetchPack(ctx, r, &s.trust.anchorRoot, s.trust.anchor, index.Pages[ordinal], nextwire.PathPage, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	page, err := nextwire.DecodePathPage(pack.Payload, s.root.Level, b.Payload)
	if err != nil {
		return nil, err
	}
	if candidateSubRoot(s.root.Level) == 0 && (len(page[0]) != 1 || page[0][0] == nil || *page[0][0] != s.trust.anchor.body.Keys.Tree) {
		return nil, ErrReference
	}
	return page, nil
}

// Author derives each introduced interior node ID from its actual
// canonical tree-plan bytes and exact coordinates, not a claimed
// caller index. The independently read verifier obtains these IDs
// from actual parent seals on the new selected reader path.
func candidateAuthoredPositionalIDs(s *candidateAuthenticatedScope, tree *candidateTreePathPlan, slot uint64, b CandidateFixtureBudget) ([]nextwire.ObjectID, error) {
	if tree.depth != s.root.Level {
		return nil, ErrHandoverUnsupported
	}
	ids := make([]nextwire.ObjectID, tree.depth-1)
	seen := make([]bool, len(ids))
	a := s.trust.anchor.body
	for _, raw := range tree.introduced {
		p, id, err := nextwire.DecodePack(raw, b.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		if p.Workspace != a.Workspace || p.Scope != a.Scope {
			return nil, ErrReference
		}
		if p.Content != nextwire.TreeNode {
			continue
		}
		var node candidateTreeNode
		if err = artifact.DecodeBounded(p.Payload, &node, b.Payload.MaxBytes); err != nil {
			return nil, err
		}
		if node.Level == 0 || node.Level >= tree.depth || node.Index != slot>>(2*node.Level) || node.Generation != s.root.Generation+1 || node.MadeBy != s.trust.grant.body.Authority {
			return nil, ErrLink
		}
		i := tree.depth - node.Level - 1
		if seen[i] {
			return nil, ErrReference
		}
		seen[i] = true
		ids[i] = id
	}
	for _, ok := range seen {
		if !ok {
			return nil, ErrReference
		}
	}
	return ids, nil
}

func candidatePositionalPacks(s *candidateAuthenticatedScope, prior nextwire.PathPagePayload, refRoot nextwire.ObjectID, slot uint64, ids []nextwire.ObjectID, b CandidateFixtureBudget) ([][]byte, nextwire.ObjectID, error) {
	index, page, err := candidateProjectPositional(s.trust.positionalIndex, prior, refRoot, s.root.Level, slot, ids, b.Payload)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	plain, err := nextwire.EncodePathPage(page, s.root.Level, b.Payload)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	a := s.trust.anchor.body
	pageWire, pageID, err := nextwire.EncodePack(a.Workspace, a.Scope, nextwire.PathPage, plain, b.MaxPackBytes)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	index.Pages[slot/64] = pageID
	plain, err = nextwire.EncodePathIndex(index, s.root.Level, b.Payload)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	indexWire, indexID, err := nextwire.EncodePack(a.Workspace, a.Scope, nextwire.PathIndex, plain, b.MaxPackBytes)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	return [][]byte{pageWire, indexWire}, indexID, nil
}
func candidateAuthorPositionalAdmission(ctx context.Context, r candidateObjectReader, s *candidateAuthenticatedScope, tree *candidateTreePathPlan, slot uint64, b CandidateFixtureBudget) ([][]byte, nextwire.ObjectID, error) {
	if tree.depth != s.root.Level {
		ids, promoted, err := candidateAuthoredGrowthIDs(s, tree, slot, b)
		if err != nil {
			return nil, nextwire.ObjectID{}, err
		}
		return candidateGrowthPacks(ctx, r, s, tree.root, promoted, slot, ids, b)
	}
	ids, err := candidateAuthoredPositionalIDs(s, tree, slot, b)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	prior, err := candidatePriorPositionalPage(ctx, r, s, slot, b)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	return candidatePositionalPacks(s, prior, tree.root, slot, ids, b)
}
func candidateVerifyPositionalAdmission(ctx context.Context, r candidateObjectReader, s, next *candidateAuthenticatedScope, slot uint64, device nextwire.DeviceID, b CandidateFixtureBudget) error {
	role := next.roles[device]
	if role == nil || role.person.Leaf == nil || *role.person.Leaf != slot || uint64(len(role.positionalPath)) != next.root.Level-1 {
		return ErrReference
	}
	var expected nextwire.ObjectID
	var err error
	if next.root.Level != s.root.Level {
		if next.root.Level != s.root.Level+1 {
			return ErrHandoverUnsupported
		}
		left := candidateOptionalTreeSeal(next.root.Seals, 0)
		if left == nil {
			return ErrReference
		}
		_, expected, err = candidateGrowthPacks(ctx, r, s, next.trust.anchor.body.Keys.Tree, left.Child, slot, role.positionalPath, b)
	} else {
		prior, readErr := candidatePriorPositionalPage(ctx, r, s, slot, b)
		if readErr != nil {
			return readErr
		}
		_, expected, err = candidatePositionalPacks(s, prior, next.trust.anchor.body.Keys.Tree, slot, role.positionalPath, b)
	}
	if err != nil {
		return err
	}
	// Actual next reader independently opened the exact selected page
	// and checked the parent seals. Equality of the deterministically
	// projected index commits to its changed page and *all* unchanged
	// page/upper references. No extra object ownership is inferred.
	if expected != next.trust.anchor.body.Keys.Paths {
		return ErrReference
	}
	return nil
}
