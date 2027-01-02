package next

import "context"

// Simulate an adversarial sender by issuing a ticket before publication,
// without consuming its private upload intent.
func (c *Client) CaptureCancellation(target ID, count uint64) (string, []byte, error) {
	u := *c.state.Upload
	s := *u.Stream
	s.ID = target
	u.Stream = &s
	b, err := c.cancellation(&u, count)
	return cancelKey(b), b, err
}

func (c *Client) SweepDelegated(ctx context.Context, limit int) (int, bool, error) {
	return c.sweepDelegated(ctx, limit)
}
