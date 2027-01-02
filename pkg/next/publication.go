package next

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
)

// A stopped request may already have reached storage. Only use the
// detached context to READ its result, never to continue the operation.
func (c *Client) outcomeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return clock.WithTimeout(context.WithoutCancel(ctx), c.clock, 5*time.Second)
}

// A pending proposal records our exact attempted control. Recovery and
// ordinary reads must never publish it, even after a process restart.
func (c *Client) settleProposal(ctx context.Context) (bool, error) {
	raw := c.state.Proposal
	h, err := checkHead(c.pinned, c.state.Head, raw, c.Genesis())
	if err != nil {
		return false, err
	}
	seen, err := c.remote.Get(ctx, slot(h.Number))
	if errors.Is(err, ErrAbsent) {
		return c.missingProposal(ctx, h)
	}
	if err != nil {
		return false, err
	}
	if bytes.Equal(seen, raw) {
		return true, c.advance(&c.state, h, raw, trail(c.state.Trail, c.pinned, h, raw))
	}
	// Only a different authorized publisher can legitimately win the
	// same slot. An invalid transition or conflicting signature under
	// the same device is still a fork, and must not erase our evidence.
	// Our own earlier attempt can land late and win against this one.
	other, err := checkHead(c.pinned, c.state.Head, seen, c.Genesis())
	if err != nil || same(h.Owner, other.Owner) && !c.state.attempted(seen) {
		return false, ErrFork
	}
	return false, c.otherWinner(other, seen, trail(c.state.Trail, c.pinned, other, seen))
}

func (c *Client) missingProposal(ctx context.Context, h *control) (bool, error) {
	if c.pinned == nil {
		// No workspace was established. Only an explicit initialization
		// can finish creating it, never opening an empty location.
		return false, ErrAbsent
	}
	if h.Number%blockSize != 0 {
		// A lost reply can span many compaction cycles. Verify the
		// exact pinned predecessor before accepting a signed boundary.
		end, raw, err := c.jump(ctx, c.pinned, c.state.Head)
		switch {
		case err == nil:
			path := []ID{hash(raw)}
			if end.Batch[h.Number%blockSize] == hash(c.state.Proposal) {
				return true, c.advance(&c.state, end, raw, path)
			}
			if same(h.Owner, end.Owner) && !slices.ContainsFunc(c.state.Attempts, func(a attempt) bool { return slices.Contains(end.Batch, a.Control) }) {
				return false, ErrFork
			}
			return false, c.otherWinner(end, raw, path)
		case !errors.Is(err, ErrAbsent):
			return false, err
		}
	}
	// Exact-key absence: keep the previously verified head and all
	// resumable rewrite work. The request may still land. A future action must start a fresh review.
	st := c.state
	st.withdraw(h.Number)
	return false, c.save(&st)
}

func (c *Client) otherWinner(h *control, raw []byte, path []ID) error {
	st := c.state
	st.Proposal, st.Completing = nil, nil
	st.Head, st.Trail = raw, path
	st.land(h, raw)
	if err := c.finishRewrites(&st); err != nil {
		return err
	}
	c.pinned = h
	return nil
}

func (c *Client) publishAttempt(ctx context.Context, h *control, raw []byte) error {
	err := put(ctx, c.remote, slot(h.Number), raw)
	if err == nil {
		if err = c.advance(&c.state, h, raw, trail(c.state.Trail, c.pinned, h, raw)); err != nil {
			return errors.Join(ErrUncertain, err)
		}
		return nil
	}
	if !errors.Is(err, context.Canceled) && !errors.Is(err, ErrFork) {
		// A later refresh must use only readback, including after a
		// quota failure. Leave the journal intact if storage is offline.
		return err
	}
	probe, cancel := c.outcomeContext(ctx)
	defer cancel()
	published, checkErr := c.settleProposal(probe)
	switch {
	case errors.Is(checkErr, ErrFork):
		return ErrFork
	case checkErr != nil:
		return errors.Join(ErrUncertain, checkErr)
	case published:
		return nil
	case c.pinned.Number >= h.Number:
		return ErrConflict
	case errors.Is(err, ErrFork):
		return ErrFork
	default:
		return err
	}
}
