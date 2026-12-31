package next

import (
	"bytes"
	"context"
	"errors"
	"slices"
)

// Attempted grants permission for automatic retry. A new or explicitly
// restarted operation stays in manual-only mode until a retryable error.
// Even a crash between a stop request and the return from storage must
// never make a foreground stop into an instruction to send later.
func (c *Client) Send(ctx context.Context, id ID) error {
	return c.deliver(ctx, id, false)
}

func (c *Client) deliver(ctx context.Context, id ID, automatic bool) error {
	i, q, err := c.find(id)
	if err != nil {
		return err
	}
	// Persist a manual retry before any network I/O. Even a stop
	// during the initial refresh must withdraw a previous auto-retry.
	if !automatic && q.Attempted && !q.Sent {
		q, err = c.setAttempted(i, q, false)
		if err != nil {
			return err
		}
	}
	if err = c.refresh(ctx); err != nil {
		return c.deliveryFailed(ctx, i, q, automatic, err)
	}
	if c.pinned.Scopes[q.Scope] != q.Anchor {
		return ErrLate
	}
	if err = c.sendParts(ctx, q); err == nil {
		err = put(ctx, c.remote, entryKey(q.Anchor, q.Route, q.ID), q.Raw)
	}
	if err != nil {
		return c.deliveryFailed(ctx, i, q, automatic, err)
	}
	if err = c.markSent(i, q); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	return c.afterSend(ctx, q)
}

// A transport failure while reading the current head has the same retry
// rules as a failure during PUT. Some adapters report a transport error
// even after Stop, so inspect both the context and the returned error.
func (c *Client) deliveryFailed(ctx context.Context, i int, q *queued, automatic bool, err error) error {
	if automatic || q.Sent || errors.Is(err, ErrFork) {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return c.interruptedSend(ctx, i, q)
	}
	if errors.Is(err, ErrInvalid) || errors.Is(err, ErrDenied) || errors.Is(err, ErrLate) {
		return err
	}
	_, markErr := c.setAttempted(i, q, true)
	return errors.Join(err, markErr)
}

func (c *Client) afterSend(ctx context.Context, q *queued) error {
	if err := c.refresh(ctx); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	if c.pinned.Scopes[q.Scope] == q.Anchor {
		return nil
	}
	if _, err := c.Sync(ctx, q.Scope); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	if _, _, err := c.find(q.ID); err == nil {
		return ErrLate
	}
	return nil
}

func (c *Client) interruptedSend(ctx context.Context, i int, q *queued) error {
	probe, cancel := c.outcomeContext(ctx)
	defer cancel()
	seen, err := c.remote.Get(probe, entryKey(q.Anchor, q.Route, q.ID))
	switch {
	case errors.Is(err, ErrAbsent):
		return ErrPaused
	case err != nil:
		return errors.Join(ErrUncertain, err)
	case !bytes.Equal(seen, q.Raw):
		return ErrFork
	}
	if err = c.markSent(i, q); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	return c.afterSend(probe, q)
}

func (c *Client) setAttempted(i int, q *queued, attempted bool) (*queued, error) {
	update := *q
	update.Attempted = attempted
	st := c.state
	st.Outbox = slices.Clone(st.Outbox)
	st.Outbox[i] = &update
	return &update, c.save(&st)
}
