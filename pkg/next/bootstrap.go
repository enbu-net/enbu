package next

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

// ForAdmission permits progress only after encountering the exact
// trusted head, and only within the same signed admission period. A
// missing compacted invitation must be renewed, never inferred.
func (p Pin) ForAdmission() Pin {
	p.follow = true
	return p
}

func (c *Client) AdmissionPeriod() ID { return c.pinned.Admission }

func (p Pin) period(h *control, raw []byte) ID {
	if p.follow && h != nil && h.Number == p.Number && hash(raw) == p.Head {
		return h.Admission
	}
	return ID{}
}

func (p Pin) checkPeriod(h *control, raw []byte, period ID) error {
	err := p.match(h, raw)
	if period != (ID{}) && h.Admission == period && errors.Is(err, ErrLate) {
		return nil
	}
	return err
}

// A fresh invitation independently authenticates both hashes. With the
// same owner at genesis and the invited tip, verify both signatures
// directly. Existing devices ALWAYS walk forward from their local pin.
// A different owner requires the full chain of signed handovers.
func (c *Client) bootstrap(ctx context.Context, p Pin) error {
	if p.Number < blockSize {
		return c.refreshPinned(ctx, p)
	}
	first, err := c.remote.Get(ctx, slot(0))
	if err != nil {
		return err
	}
	root, err := checkHead(nil, nil, first, p.Genesis)
	if err != nil {
		return err
	}
	raw, err := c.remote.Get(ctx, slot(p.Number))
	if errors.Is(err, ErrAbsent) {
		return ErrFork
	}
	if err != nil {
		return err
	}
	h, err := decodeHead(raw)
	if err != nil {
		return err
	}
	if err = p.match(h, raw); err != nil {
		return err
	}
	if !same(h.Owner, root.Owner) {
		return c.refreshPinned(ctx, p)
	}
	var msg signed
	if artifact.DecodeBounded(raw, &msg, maxFrame) != nil ||
		signing.Verify(root.Owner.Key, controlDomain, msg.Body, msg.Sig) != nil {
		return ErrDenied
	}
	for s := range root.Scopes {
		if h.Scopes[s] == (ID{}) {
			return ErrIncomplete
		}
	}
	// This tentative pin exists in memory only. Reject expired invitations
	// before committing anything to the local journal.
	c.pinned = h
	c.state.Head = raw
	c.state.Trail = trail(nil, nil, h, raw)
	if err = c.refreshPinned(ctx, p); err != nil {
		return err
	}
	return c.save(&c.state)
}

// A second invitation can predate this device's most recent good pin.
// Verify the complete path to that pin without replacing it or accepting
// an older head. A compacted, unavailable invitation needs a new code.
func (c *Client) earlierPeriod(ctx context.Context, p Pin) (ID, error) {
	raw, err := c.remote.Get(ctx, slot(p.Number))
	if errors.Is(err, ErrAbsent) {
		return ID{}, ErrLate
	}
	if err != nil {
		return ID{}, err
	}
	h, err := decodeHead(raw)
	if err != nil || p.match(h, raw) != nil {
		return ID{}, ErrFork
	}
	period := h.Admission
	for h.Number < c.pinned.Number {
		if h.Admission != period || !same(h.Owner, c.pinned.Owner) {
			return ID{}, ErrLate
		}
		next, e := c.remote.Get(ctx, slot(h.Number+1))
		if errors.Is(e, ErrAbsent) {
			h, raw, e = c.jump(ctx, h, raw)
		} else if e == nil {
			h, e = checkHead(h, raw, next, c.Genesis())
			raw = next
		}
		if errors.Is(e, ErrAbsent) {
			return ID{}, ErrLate
		}
		if e != nil {
			return ID{}, e
		}
	}
	if hash(raw) != hash(c.state.Head) {
		return ID{}, ErrFork
	}
	return period, nil
}
