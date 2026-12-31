package next

import (
	"context"
	"errors"
	"slices"
)

// Before extending the set of recovery devices, drain the bounded
// current batch under the existing authority. Do not wrap a ticket for
// an unconfirmed recipient. A larger queue continues on ordinary ticks.
func (c *Client) forwardCancellations(ctx context.Context, h *control) error {
	if !same(c.card, c.pinned.Owner) || len(h.Guardians) <= len(c.pinned.Guardians) {
		return ErrDenied
	}
	return c.drainCancellations(ctx)
}

func (c *Client) drainCancellations(ctx context.Context) error {
	if !same(c.card, c.pinned.Owner) {
		return ErrDenied
	}
	names, err := c.cancellationNames(ctx, cancelPrefix)
	if err != nil || len(names) == 0 {
		return err
	}
	slices.Sort(names)
	cur := c.cancellationProgress(names)
	left := AutoDeletes
	for _, name := range names {
		if left <= 0 {
			return ErrCleanupPending
		}
		t, err := c.readCancellation(ctx, name)
		// A stale, malformed or unrelated ticket never grants a delete.
		// It must not give a writer veto power over adding recovery either.
		if errors.Is(err, ErrInvalid) || errors.Is(err, ErrDenied) || errors.Is(err, ErrConflict) || errors.Is(err, ErrAbsent) {
			continue
		}
		if err != nil {
			return err
		}
		cur.Name = name
		n, more, err := c.eraseCancellation(ctx, t, left, cur)
		if err != nil || more {
			return errors.Join(ErrCleanupPending, err, c.writeLocal(cancelProgress, cancelProgressDomain, cur))
		}
		left -= n
	}
	return nil
}

// An unconfirmed genesis cannot be retried from a passive open. Explicit
// initialization can resume the same candidate only after reading it back.
func (c *Client) resumeCreation(ctx context.Context) (*Client, error) {
	if err := c.load(ID{}); err != nil {
		return nil, err
	}
	if c.pinned != nil || c.state.Proposal == nil {
		return nil, ErrConflict
	}
	h, err := checkHead(nil, nil, c.state.Proposal, c.Genesis())
	if err != nil || !same(h.Owner, c.card) {
		return nil, ErrFork
	}
	if _, err = c.settleProposal(ctx); errors.Is(err, ErrAbsent) {
		err = c.publishAttempt(ctx, h, c.state.Proposal)
	}
	if err != nil {
		return nil, err
	}
	if err = c.refresh(ctx); err != nil {
		return nil, err
	}
	return c, nil
}
