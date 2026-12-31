package next

import (
	"bytes"
	"context"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

// A signed boundary summarizes the EXACT record IDs of up to 64
// uninterrupted slots under one owner. Never jump over a handover.
// The first record of each block stays permanently addressable.
const blockSize uint64 = 64

// Compaction is explicitly opt-in. A backend must guarantee strong
// read-after-create and exact retirement. Ordinary data deletion cannot
// be used to target controls.
type compactStore interface {
	RetireControl(ctx context.Context, key string, expected ID) error
}

func trail(prior []ID, old, h *control, raw []byte) []ID {
	if h.Number%blockSize == 0 {
		return []ID{hash(raw)}
	}
	if old == nil || !same(old.Owner, h.Owner) || len(prior) == 0 {
		return nil
	}
	return append(slices.Clone(prior), hash(raw))
}

func boundary(n uint64) uint64 { return n - n%blockSize + blockSize }

func summary(old *control, prior, b []byte) (*control, error) {
	h, err := decodeHead(b)
	if err != nil {
		return nil, err
	}
	if h.Number != boundary(old.Number) || len(h.Batch) != int(blockSize) ||
		h.Batch[old.Number%blockSize] != hash(prior) || !same(old.Owner, h.Owner) {
		return nil, ErrFork
	}
	for scope := range old.Scopes {
		if h.Scopes[scope] == (ID{}) {
			return nil, ErrIncomplete
		}
	}
	var msg signed
	if artifact.DecodeBounded(b, &msg, maxFrame) != nil || signing.Verify(old.Owner.Key, controlDomain, msg.Body, msg.Sig) != nil {
		return nil, ErrDenied
	}
	return h, nil
}

// A missing successor might have been compacted. Only a signed boundary
// including our exact pin permits a jump. A missing pin without one stops.
func (c *Client) jump(ctx context.Context, old *control, raw []byte) (*control, []byte, error) {
	n := boundary(old.Number)
	if n <= old.Number {
		return nil, nil, ErrAbsent
	}
	b, err := c.remote.Get(ctx, slot(n))
	if err != nil {
		return nil, nil, err
	}
	h, err := summary(old, raw, b)
	return h, b, err
}

func (c *Client) Refresh(ctx context.Context) error { return c.refresh(ctx) }

func (c *Client) refresh(ctx context.Context) error {
	return c.refreshPinned(ctx, Pin{})
}

func (c *Client) refreshPinned(ctx context.Context, p Pin) error {
	if c.state.Proposal != nil {
		if _, err := c.settleProposal(ctx); err != nil {
			return err
		}
	}
	period := p.period(c.pinned, c.state.Head)
	if p.follow && c.pinned != nil && p.Number < c.pinned.Number {
		prior, e := c.earlierPeriod(ctx, p)
		if e != nil {
			return e
		}
		period = prior
	}
	return c.followHead(ctx, p, period)
}

func (c *Client) followHead(ctx context.Context, p Pin, period ID) error {
	head, raw, path := c.pinned, c.state.Head, c.state.Trail
	st := c.state
	if head != nil {
		seen, err := c.remote.Get(ctx, slot(head.Number))
		switch {
		case errors.Is(err, ErrAbsent):
			head, raw, err = c.jump(ctx, head, raw)
			if err != nil {
				return errors.Join(ErrFork, err)
			}
			path = []ID{hash(raw)}
			st.land(head, raw)
		case err != nil:
			return err
		case !bytes.Equal(seen, raw):
			return ErrFork
		}
	}
	for {
		var n uint64
		if head != nil {
			n = head.Number + 1
		}
		b, err := c.remote.Get(ctx, slot(n))
		var h *control
		if errors.Is(err, ErrAbsent) && head != nil {
			h, b, err = c.jump(ctx, head, raw)
			if errors.Is(err, ErrAbsent) {
				break
			}
		} else if err == nil {
			h, err = checkHead(head, raw, b, c.Genesis())
		}
		if err != nil {
			return err
		}
		if period == (ID{}) {
			period = p.period(h, b)
		}
		path = trail(path, head, h, b)
		head, raw = h, b
		st.land(h, b)
	}
	if err := p.checkPeriod(head, raw, period); err != nil {
		return err
	}
	if head == c.pinned {
		return nil
	}
	return c.advance(&st, head, raw, path)
}

func (c *Client) compact(ctx context.Context, h *control, cur *cursor, limit int) (int, error) {
	r, ok := c.remote.(compactStore)
	if !ok || len(h.Batch) == 0 {
		return 0, nil
	}
	// Only after every plan in this block has completed. The boundary and
	// genesis never qualify. A changed or unreadable slot stops the sweep.
	n := 0
	for cur.Compacted < blockSize-1 {
		if n == limit {
			return n, ErrPending
		}
		pos := cur.Compacted + 1
		name := slot(h.Number - blockSize + pos)
		err := r.RetireControl(ctx, name, h.Batch[pos])
		if err != nil && !errors.Is(err, ErrAbsent) {
			return n, err
		}
		n++
		cur.Compacted++
	}
	return n, nil
}

func (p Pin) match(head *control, raw []byte) error {
	if p.Head != (ID{}) {
		if head.Number > p.Number {
			return ErrLate
		}
		if head.Number < p.Number || hash(raw) != p.Head {
			return ErrFork
		}
	}
	return nil
}
