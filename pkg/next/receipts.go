package next

import (
	"bytes"
	"context"
	"crypto/rand"
	"slices"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

const (
	receiptPrefix = "p-"
	// Empty checkpoints certify nothing. They leave only their closed
	// anchor behind and never age receipts or undo history.
	closedAnchors = 256
	// An editor can stay offline for this many nonempty checkpoints and
	// still learn whether each of its edits was included. Longer proofs
	// live in their own objects to keep the frequently read root small.
	receiptWindow = 128
	refusedEdits  = 256
	inlineProofs  = 16
)

type receipt struct {
	_      struct{} `cbor:",toarray"`
	Anchor ID
	Inline []byte
	Key    []byte
	Pages  []proofPage
}
type proofPage struct {
	_     struct{} `cbor:",toarray"`
	First ID
	Last  ID
	ID    ID
}

func coverage(group []wire.StatementID) ([]byte, error) {
	return wire.EncodeCoverageDelta(&wire.CoverageDelta{
		Covered: append([]wire.StatementID{}, group...), Handles: []wire.StatementID{},
	}, budget())
}

// A long-unattended inbox can exceed both a single frame and a decoder
// collection limit. Preserve exact membership proofs in sorted pages.
// Independent keys let a receipt expire without reissuing every page.
func (c *Client) cover(ctx context.Context, v *view) error {
	if len(v.applied) == 0 {
		v.closeEmpty()
		return nil
	}
	slices.SortFunc(v.applied, func(a, b wire.StatementID) int { return bytes.Compare(a[:], b[:]) })
	r := &receipt{Anchor: v.anchor}
	if len(v.applied) <= inlineProofs {
		raw, err := coverage(v.applied)
		if err != nil {
			return err
		}
		r.Inline = raw
	} else {
		if err := c.writeProofs(ctx, v, r); err != nil {
			return err
		}
	}
	v.snap.Receipts = append(v.snap.Receipts, r)
	if len(v.snap.Receipts) > receiptWindow {
		old := v.snap.Receipts[0]
		for _, p := range old.Pages {
			v.retired = append(v.retired, objectKey(receiptPrefix, p.ID))
		}
		clear(old.Key)
		v.snap.Receipts = v.snap.Receipts[1:]
	}
	return nil
}

// refuse tells an author that its content was unusable. Signing the same
// missing or damaged body again could never succeed.
func (v *view) refuse() {
	for _, w := range v.withheld {
		if w.Unusable {
			v.snap.Refused = append(v.snap.Refused, w.ID)
		}
	}
	if n := len(v.snap.Refused); n > refusedEdits {
		v.snap.Refused = v.snap.Refused[n-refusedEdits:]
	}
}

func (v *view) closeEmpty() {
	if v.anchor == (ID{}) {
		return
	}
	v.snap.Closed = append(v.snap.Closed, v.anchor)
	if n := len(v.snap.Closed); n > closedAnchors {
		v.snap.Closed = v.snap.Closed[n-closedAnchors:]
	}
}

// evidence reports whether the retained evidence is complete for an inbox.
// Together with an unmatched receipt it proves that an edit was left out.
// Without that evidence, an unmatched edit may have been accepted long ago.
func (v *view) evidence(a ID) bool {
	return slices.Contains(v.snap.Closed, a) ||
		slices.ContainsFunc(v.snap.Receipts, func(r *receipt) bool { return r.Anchor == a })
}

func (c *Client) proof(ctx context.Context, s Scope, r *receipt, p proofPage) ([]byte, error) {
	enc, err := readID(ctx, c.remote, receiptPrefix, p.ID)
	if err != nil {
		return nil, err
	}
	return crypt(r.Key, enc, associated(s, receiptPrefix), false)
}

func markCovered(raw []byte, covered map[ID]bool) error {
	delta, err := wire.DecodeCoverageDelta(raw, budget())
	if err != nil {
		return err
	}
	for _, id := range delta.Covered {
		if _, ok := covered[ID(id)]; ok {
			covered[ID(id)] = true
		}
	}
	return nil
}

func (p proofPage) relevant(wanted map[ID]bool) bool {
	for id, found := range wanted {
		if !found && bytes.Compare(p.First[:], id[:]) <= 0 && bytes.Compare(p.Last[:], id[:]) >= 0 {
			return true
		}
	}
	return false
}

func (c *Client) acknowledge(ctx context.Context, v *view) error {
	wanted, anchors := map[ID]bool{}, map[ID]bool{}
	for _, q := range c.state.Outbox {
		if q.Scope == v.scope && q.Anchor != v.anchor {
			wanted[q.ID], anchors[q.Anchor] = false, true
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	if err := c.matchProofs(ctx, v, wanted, anchors); err != nil {
		return err
	}
	st := c.state
	var released []*queued
	st.Outbox = slices.DeleteFunc(slices.Clone(st.Outbox), func(q *queued) bool {
		if q.Scope == v.scope && wanted[q.ID] {
			released = append(released, q)
			return true
		}
		return false
	})
	if len(released) == 0 {
		return nil
	}
	if err := c.save(&st); err != nil {
		return err
	}
	for _, q := range released {
		if err := c.clean(q); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) writeProofs(ctx context.Context, v *view, r *receipt) error {
	r.Key = make([]byte, 32)
	rand.Read(r.Key)
	for group := range slices.Chunk(v.applied, 16384) {
		raw, err := coverage(group)
		if err != nil {
			return err
		}
		enc, err := crypt(r.Key, raw, associated(v.scope, receiptPrefix), true)
		clear(raw)
		if err != nil {
			return err
		}
		id := hash(enc)
		if err := put(ctx, c.remote, objectKey(receiptPrefix, id), enc); err != nil {
			return err
		}
		r.Pages = append(r.Pages, proofPage{First: ID(group[0]), Last: ID(group[len(group)-1]), ID: id})
	}
	if len(r.Pages) > 4096 {
		return ErrLimit
	}
	return nil
}

func (c *Client) matchProofs(ctx context.Context, v *view, wanted, anchors map[ID]bool) error {
	for _, r := range slices.Backward(v.snap.Receipts) {
		// Every edit names the only inbox which can accept it.
		if !anchors[r.Anchor] {
			continue
		}
		if len(r.Pages) == 0 {
			if err := markCovered(r.Inline, wanted); err != nil {
				return err
			}
		}
		for _, p := range r.Pages {
			if !p.relevant(wanted) {
				continue
			}
			raw, err := c.proof(ctx, v.scope, r, p)
			if err != nil {
				return err
			}
			err = markCovered(raw, wanted)
			clear(raw)
			if err != nil {
				return err
			}
		}
	}
	return nil
}
