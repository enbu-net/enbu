package next

import (
	"context"
	"errors"
	"strconv"
)

// A signed count is only a claim. The sender confirmed every part but the
// last, so one of the final two parts exists unless an earlier sweep has
// already erased the tail. Otherwise find the real end, or a tiny ticket
// could demand trillions of empty deletes.
func (c *Client) trimExtent(ctx context.Context, d *discard) error {
	if d.Count <= AutoDeletes {
		return nil
	}
	for _, back := range []uint64{2, 1} {
		found, err := c.hasPart(ctx, d, d.Count-back)
		if err != nil || found {
			return err
		}
	}
	base := prefix(d.Scope, d.Stream)
	names, err := c.remote.List(ctx, base+"-")
	if errors.Is(err, ErrLimit) {
		return c.searchExtent(ctx, d)
	}
	if err != nil {
		return errors.Join(ErrIncomplete, err)
	}
	var end uint64
	for _, name := range names {
		if len(name) != len(base)+17 {
			continue
		}
		i, err := strconv.ParseUint(name[len(base)+1:], 16, 64)
		if err == nil && i < d.Count {
			end = max(end, i+1)
		}
	}
	d.Count = end
	return nil
}

// Parts vanish from the end, in batches that can finish out of order. A
// stream too long to list still ends within one batch of the boundary.
func (c *Client) searchExtent(ctx context.Context, d *discard) error {
	low, high := uint64(0), d.Count-1
	for high-low > 1 {
		mid := low + (high-low)/2
		found, err := c.hasPart(ctx, d, mid)
		if err != nil {
			return err
		}
		if found {
			low = mid
		} else {
			high = mid
		}
	}
	d.Count = min(d.Count, high+AutoDeletes)
	return nil
}

func (c *Client) hasPart(ctx context.Context, d *discard, i uint64) (bool, error) {
	_, err := c.remote.Get(ctx, part(prefix(d.Scope, d.Stream), i))
	if errors.Is(err, ErrAbsent) {
		return false, nil
	}
	if err != nil {
		return false, errors.Join(ErrIncomplete, err)
	}
	return true, nil
}
