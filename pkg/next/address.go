package next

import (
	"context"
	"errors"
)

// CheckStorageCopy is read-only on both stores. Call before and after the
// full copy comparison with all writers paused. The same credentials must
// reach both endpoints, even if the session was opened with other ones.
func (c *Client) CheckStorageCopy(ctx context.Context, source, target Remote) error {
	if c.Unfinished() || len(c.state.Completing) != 0 {
		return ErrPending
	}
	if _, err := c.local.Read(preparedName); err == nil {
		return ErrPending
	} else if !errors.Is(err, ErrAbsent) {
		return err
	}
	if err := c.Refresh(ctx); err != nil {
		return err
	}
	for _, remote := range []Remote{source, target} {
		if err := c.checkMirror(ctx, remote); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (c *Client) checkMirror(ctx context.Context, remote Remote) error {
	p := c.Pin()
	if err := checkIDAt(ctx, remote, slot(0), p.Genesis); err != nil {
		return err
	}
	if err := checkIDAt(ctx, remote, slot(p.Number), p.Head); err != nil {
		return err
	}
	for _, a := range c.pinned.Scopes {
		if _, err := readID(ctx, remote, snapshotPrefix, a); err != nil {
			return err
		}
		names, err := remote.List(ctx, inbox(a))
		if err != nil {
			return err
		}
		if len(names) > 0 {
			return ErrPending
		}
	}
	if _, err := remote.Get(ctx, slot(p.Number+1)); err == nil {
		return ErrConflict
	} else if !errors.Is(err, ErrAbsent) {
		return err
	}
	return nil
}

func checkIDAt(ctx context.Context, remote Remote, key string, want ID) error {
	raw, err := remote.Get(ctx, key)
	if err != nil {
		return err
	}
	if hash(raw) != want {
		return ErrFork
	}
	return nil
}
