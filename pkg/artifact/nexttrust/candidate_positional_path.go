package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateLoadPositionalIndex(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, depth uint64, b CandidateFixtureBudget) error {
	a := t.anchor
	pack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, a.body.Keys.Paths, nextwire.PathIndex, b.MaxPackBytes)
	if err != nil {
		return err
	}
	index, err := nextwire.DecodePathIndex(pack.Payload, depth, b.Payload)
	if err != nil {
		return err
	}
	t.positionalIndex = index
	t.pathIndexLoads++
	return nil
}

func candidateFetchPositionalHints(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, root *candidateRootTree, leaf uint64, b CandidateFixtureBudget) ([]candidatePathHint, error) {
	index := t.positionalIndex
	if index == nil {
		return nil, artifact.ErrInvalid
	}
	ordinal := leaf / 64
	if ordinal >= uint64(len(index.Pages)) {
		return nil, ErrReference
	}
	pagePack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, t.anchor, index.Pages[ordinal], nextwire.PathPage, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	page, err := nextwire.DecodePathPage(pagePack.Payload, root.Level, b.Payload)
	if err != nil {
		return nil, err
	}
	t.pathPageLoads++
	ids, err := nextwire.SelectedPath(index, page, t.anchor.body.Keys.Tree, root.Level, leaf, b.Payload)
	if err != nil {
		return nil, ErrReference
	}
	if len(ids) == 0 {
		return []candidatePathHint{}, nil
	}
	batch, ok := reader.(candidateBatchObjectReader)
	if !ok || !batch.candidateCanBatch() {
		return nil, ErrHandoverUnsupported
	}
	raws, err := batch.candidateBatch(ctx, &t.anchorRoot, ids, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	if len(raws) != len(ids) {
		return nil, ErrReference
	}
	hints := make([]candidatePathHint, len(ids))
	for i, id := range ids {
		level := root.Level - uint64(i) - 1
		pack, err := checkExactPack(t.anchor, id, nextwire.TreeNode, raws[i], b.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		node, err := candidateDecodeTreeNode(pack, t, level, leaf>>(2*level), root.Generation, b)
		if err != nil {
			return nil, err
		}
		hints[i] = candidatePathHint{id: id, node: node}
	}
	t.pathBatches++
	return hints, nil
}
