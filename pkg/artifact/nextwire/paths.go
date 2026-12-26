package nextwire

import "github.com/enbu-net/enbu/pkg/artifact"

// PathIndexPayload uses the normative positional CDDL. Page n names the
// subtree rooted at leaf ordinal 64*n; no sparse ordinal tuple is
// accepted. A codec shape alone cannot establish that the selected
// subtree is occupied or that all referenced nodes are authentic.
type PathIndexPayload struct {
	_     struct{} `cbor:",toarray"`
	Upper [][]*ObjectID
	Pages []ObjectID
}

// PathPagePayload is a positional matrix of interior node references.
// The leaf itself is fetched using its authenticated parent's seal.
type PathPagePayload [][]*ObjectID

func pathSubRoot(depth uint64) (uint64, bool) {
	if depth == 0 || depth > 32 {
		return 0, false
	}
	if depth <= 3 {
		return 0, true
	}
	return depth - 3, true
}
func pathRowWidth(level uint64) uint64 { return uint64(1) << (2 * level) }

func pathRowsShape(rows [][]*ObjectID, first, count uint64, remaining *int) error {
	if rows == nil || uint64(len(rows)) != count {
		return artifact.ErrInvalid
	}
	for i, row := range rows {
		if row == nil || uint64(len(row)) > pathRowWidth(first+uint64(i)) {
			return artifact.ErrInvalid
		}
		if len(row) > *remaining {
			return ErrPayloadBudget
		}
		*remaining -= len(row)
	}
	return nil
}

func pathIndexShape(index *PathIndexPayload, depth uint64, budget PayloadBudget) error {
	sub, ok := pathSubRoot(depth)
	if !ok || index == nil || index.Pages == nil {
		return artifact.ErrInvalid
	}
	if budget.MaxBytes < 0 || budget.MaxItems < 0 || len(index.Pages) > budget.MaxItems {
		return ErrPayloadBudget
	}
	if uint64(len(index.Pages)) > pathRowWidth(sub) {
		return artifact.ErrInvalid
	}
	remaining := budget.MaxItems - len(index.Pages)
	upper := uint64(0)
	if sub > 1 {
		upper = sub - 1
	}
	return pathRowsShape(index.Upper, 1, upper, &remaining)
}

func pathPageShape(page PathPagePayload, depth uint64, budget PayloadBudget) error {
	sub, ok := pathSubRoot(depth)
	if !ok {
		return artifact.ErrInvalid
	}
	if budget.MaxBytes < 0 || budget.MaxItems < 0 {
		return ErrPayloadBudget
	}
	remaining := budget.MaxItems
	return pathRowsShape(page, 0, depth-sub, &remaining)
}

func EncodePathIndex(index *PathIndexPayload, depth uint64, budget PayloadBudget) ([]byte, error) {
	if err := pathIndexShape(index, depth, budget); err != nil {
		return nil, err
	}
	raw, err := artifact.EncodeBounded(index, budget.MaxBytes)
	if err != nil {
		return nil, ErrPayloadBudget
	}
	return raw, nil
}
func DecodePathIndex(raw []byte, depth uint64, budget PayloadBudget) (*PathIndexPayload, error) {
	var index PathIndexPayload
	if err := decodeBudgetedPayload(raw, &index, budget, len(raw)); err != nil {
		return nil, err
	}
	if err := pathIndexShape(&index, depth, budget); err != nil {
		return nil, err
	}
	return &index, nil
}
func EncodePathPage(page PathPagePayload, depth uint64, budget PayloadBudget) ([]byte, error) {
	if err := pathPageShape(page, depth, budget); err != nil {
		return nil, err
	}
	raw, err := artifact.EncodeBounded(page, budget.MaxBytes)
	if err != nil {
		return nil, ErrPayloadBudget
	}
	return raw, nil
}
func DecodePathPage(raw []byte, depth uint64, budget PayloadBudget) (PathPagePayload, error) {
	var page PathPagePayload
	if err := decodeBudgetedPayload(raw, &page, budget, len(raw)); err != nil {
		return nil, err
	}
	if err := pathPageShape(page, depth, budget); err != nil {
		return nil, err
	}
	return page, nil
}

// SelectedPath returns only positional hints. Callers independently
// check the exact object hashes, parent seals, level/index, generation
// and authority before using or opening a path. Truncated/missing
// positions fail rather than scanning additional pages or inventing
// sparse ordinal semantics.
func SelectedPath(index *PathIndexPayload, page PathPagePayload, root ObjectID, depth, leaf uint64, budget PayloadBudget) ([]ObjectID, error) {
	if err := pathIndexShape(index, depth, budget); err != nil {
		return nil, err
	}
	if err := pathPageShape(page, depth, budget); err != nil {
		return nil, err
	}
	if depth < 32 && leaf>>(2*depth) != 0 {
		return nil, artifact.ErrInvalid
	}
	sub, _ := pathSubRoot(depth)
	if sub == 0 && (len(page[0]) != 1 || page[0][0] == nil || *page[0][0] != root) {
		return nil, artifact.ErrInvalid
	}
	ordinal := leaf / 64
	if ordinal >= uint64(len(index.Pages)) {
		return nil, artifact.ErrInvalid
	}
	out := make([]ObjectID, 0, depth-1)
	for fromRoot := uint64(1); fromRoot < depth; fromRoot++ {
		global := leaf >> (2 * (depth - fromRoot))
		var row []*ObjectID
		var pos uint64
		if fromRoot < sub {
			row = index.Upper[fromRoot-1]
			pos = global
		} else {
			row = page[fromRoot-sub]
			pos = global % pathRowWidth(fromRoot-sub)
		}
		if pos >= uint64(len(row)) || row[pos] == nil {
			return nil, artifact.ErrInvalid
		}
		out = append(out, *row[pos])
	}
	return out, nil
}
