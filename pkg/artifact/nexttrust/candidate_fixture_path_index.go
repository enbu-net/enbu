package nexttrust

import (
	"context"
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// CandidateFixturePathMode chooses a read strategy, not a trust assertion.
// The sparse indexed format is an isolated proposal, not protocol CDDL.
type CandidateFixturePathMode uint8

const (
	CandidateFixtureDirectPath CandidateFixturePathMode = iota
	CandidateFixtureSparseIndexedPath
	CandidateFixturePositionalIndexedPath
)

type candidateSparsePathIndex struct {
	_     struct{} `cbor:",toarray"`
	Upper [][]*nextwire.ObjectID
	Pages []candidateSparsePathRef
}
type candidateSparsePathRef struct {
	_       struct{} `cbor:",toarray"`
	Ordinal uint64
	Page    nextwire.ObjectID
}
type candidatePathHint struct {
	id   nextwire.ObjectID
	node *candidateTreeNode
}

func candidateSubRoot(depth uint64) uint64 {
	if depth <= 3 {
		return 0
	}
	return depth - 3
}
func candidateWidth(level uint64) uint64 {
	// Upper/page rows never reach leaf level 32, so this is a
	// nonoverflowing bound on positional rows (up to 4^31).
	return uint64(1) << (2 * level)
}
func candidateIndexShape(index *candidateSparsePathIndex, depth uint64, b CandidateFixtureBudget) error {
	if depth < 2 || depth > 32 || index.Upper == nil || index.Pages == nil {
		return artifact.ErrInvalid
	}
	sub := candidateSubRoot(depth)
	upper := uint64(0)
	if sub > 1 {
		upper = sub - 1
	}
	if uint64(len(index.Upper)) != upper {
		return ErrReference
	}
	remaining := b.Payload.MaxItems
	if len(index.Pages) > remaining {
		return nextwire.ErrPayloadBudget
	}
	remaining -= len(index.Pages)
	for i, row := range index.Upper {
		if row == nil || uint64(len(row)) > candidateWidth(uint64(i)+1) {
			return artifact.ErrInvalid
		}
		if len(row) > remaining {
			return nextwire.ErrPayloadBudget
		}
		remaining -= len(row)
	}
	maxOrdinal := candidateWidth(sub)
	for i := range index.Pages {
		p := &index.Pages[i]
		if p.Ordinal >= maxOrdinal || i > 0 && index.Pages[i-1].Ordinal >= p.Ordinal {
			return artifact.ErrInvalid
		}
	}
	return nil
}
func candidateLoadIndex(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, depth uint64, b CandidateFixtureBudget) error {
	a := t.anchor
	pack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, a.body.Keys.Paths, nextwire.PathIndex, b.MaxPackBytes)
	if err != nil {
		return err
	}
	var index candidateSparsePathIndex
	if err = artifact.DecodeBounded(pack.Payload, &index, b.Payload.MaxBytes); err != nil {
		return err
	}
	if err = candidateIndexShape(&index, depth, b); err != nil {
		return err
	}
	t.pathIndex = &index
	t.pathIndexLoads++
	return nil
}

func candidateIndexedPage(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, depth, leaf uint64, b CandidateFixtureBudget) ([][]*nextwire.ObjectID, error) {
	index := t.pathIndex
	if index == nil {
		return nil, artifact.ErrInvalid
	}
	ordinal := leaf / 64
	i := sort.Search(len(index.Pages), func(i int) bool { return index.Pages[i].Ordinal >= ordinal })
	if i == len(index.Pages) || index.Pages[i].Ordinal != ordinal {
		return nil, ErrReference
	}
	a := t.anchor
	pack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, index.Pages[i].Page, nextwire.PathPage, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	var page [][]*nextwire.ObjectID
	if err = artifact.DecodeBounded(pack.Payload, &page, b.Payload.MaxBytes); err != nil {
		return nil, err
	}
	sub := candidateSubRoot(depth)
	if uint64(len(page)) != depth-sub {
		return nil, ErrReference
	}
	remaining := b.Payload.MaxItems
	for i, row := range page {
		if row == nil || uint64(len(row)) > candidateWidth(uint64(i)) {
			return nil, artifact.ErrInvalid
		}
		if len(row) > remaining {
			return nil, nextwire.ErrPayloadBudget
		}
		remaining -= len(row)
	}
	if sub == 0 && (len(page[0]) != 1 || page[0][0] == nil || *page[0][0] != a.body.Keys.Tree) {
		return nil, ErrReference
	}
	t.pathPageLoads++
	return page, nil
}

func candidateHintID(index *candidateSparsePathIndex, page [][]*nextwire.ObjectID, depth, leaf, fromRoot uint64) (nextwire.ObjectID, error) {
	sub := candidateSubRoot(depth)
	global := leaf >> (2 * (depth - fromRoot))
	var row []*nextwire.ObjectID
	var slot uint64
	if fromRoot < sub {
		row = index.Upper[fromRoot-1]
		slot = global
	} else {
		row = page[fromRoot-sub]
		slot = global % candidateWidth(fromRoot-sub)
	}
	if slot >= uint64(len(row)) || row[slot] == nil {
		return nextwire.ObjectID{}, ErrReference
	}
	return *row[slot], nil
}

// Fetch selected interior nodes using the independently read signed index.
// These are *hints*, not a verified path: the actual parent walk must
// match every object ID and generation before using each node.
func candidatePrefetchHints(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, root *candidateRootTree, leaf uint64, b CandidateFixtureBudget) ([]candidatePathHint, error) {
	page, err := candidateIndexedPage(ctx, reader, t, root.Level, leaf, b)
	if err != nil {
		return nil, err
	}
	hints := make([]candidatePathHint, 0, root.Level-1)
	for level := uint64(1); level < root.Level; level++ {
		id, err := candidateHintID(t.pathIndex, page, root.Level, leaf, level)
		if err != nil {
			return nil, err
		}
		height := root.Level - level
		node, err := candidateReadNode(ctx, reader, t, id, height, leaf>>(2*height), root.Generation, b)
		if err != nil {
			return nil, err
		}
		hints = append(hints, candidatePathHint{id: id, node: node})
	}
	return hints, nil
}
