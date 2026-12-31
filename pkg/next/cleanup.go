package next

import (
	"context"
	"errors"
	"slices"
)

// Only the private, signed pre-publication intent can mint a discard.
// An outbox item (including one with a lost response) is never eligible.
// Count includes the one part that may have landed before an interrupted PUT.
type batchDeleter interface {
	DeleteParts(ctx context.Context, keys []string) error
}

type discard struct {
	_        struct{} `cbor:",toarray"`
	Scope    Scope
	Stream   ID
	Count    uint64
	Ticket   []byte
	Audience ID
	// A control may name this stream. Reread its use before deletion.
	Rewritten bool
}

func (c *Client) CancelUpload(expected Progress) error {
	return c.Cancel(context.Background(), expected)
}

func (c *Client) Cancel(ctx context.Context, expected Progress) error {
	current, ok := c.Progress()
	if !ok || current != expected {
		return ErrConflict
	}
	st := c.state
	u := st.Upload
	if streamID(u.Scope, u.Access, c.id, u.Name, u.Stream.Salt) != u.Stream.ID {
		return ErrInvalid
	}
	d := discard{Scope: u.Scope, Stream: u.Stream.ID, Count: partCount(u.Stream.Size) + 1}
	// An owner can lose delete authority between batches. Keep the
	// authenticated cancellation until all parts are gone or delegated.
	if u.Proof != (ID{}) {
		ticket, err := c.cancellation(u, d.Count)
		if err != nil {
			return err
		}
		d.Ticket, d.Audience = ticket, c.recipientSet()
	}
	st.Abandoned = append(slices.Clone(st.Abandoned), d)
	st.Upload = nil
	if err := c.save(&st); err != nil {
		return err
	}
	clear(u.Proof[:])
	clear(u.Stream.Key)
	_, err := c.SweepCancelled(ctx, 512)
	return err
}

func (c *Client) CleanupRemaining() uint64 {
	var total uint64
	for _, d := range c.state.Abandoned {
		total += d.Count
	}
	return total
}

// SweepCancelled is also safe to retry after loss of a DELETE response.
// The durable cursor advances only past confirmed deletes or exact absence.
func (c *Client) SweepCancelled(ctx context.Context, limit int) (int, error) {
	if limit < 1 {
		return 0, ErrLimit
	}
	if err := c.readdress(ctx); err != nil {
		return 0, err
	}
	queue := slices.Clone(c.state.Abandoned)
	guards := map[Scope]map[string]bool{}
	var remaining []discard
	n := 0
	var err error
	for len(queue) > 0 && n < limit && err == nil {
		d := queue[0]
		var done int
		done, err = c.sweepOne(ctx, &d, limit-n, guards)
		n += done
		queue = queue[1:]
		// A stream still in use, or not yet checked, never stops the others.
		if d.Count > 0 {
			remaining = append(remaining, d)
		}
	}
	remaining = append(remaining, queue...)
	if n != 0 || len(remaining) != len(c.state.Abandoned) {
		// Delivery can advance our verified head. Persist progress on
		// the latest journal, never the snapshot before the refresh.
		st := c.state
		st.Abandoned = remaining
		err = errors.Join(err, c.save(&st))
	}
	return n, err
}

// sweepOne leaves a zero count only when nothing remains for this device.
func (c *Client) sweepOne(ctx context.Context, d *discard, limit int, guards map[Scope]map[string]bool) (int, error) {
	if d.Count == 0 || d.Stream == (ID{}) || d.Scope == (Scope{}) {
		return 0, ErrInvalid
	}
	if len(d.Ticket) > 0 && !same(c.card, c.pinned.Owner) {
		if err := c.deliverCancellation(ctx, d); err != nil {
			return 0, err
		}
		d.Count = 0
		return 1, nil
	}
	if d.Rewritten {
		use, err := c.usage(ctx, d, guards)
		if use == liveStream {
			d.Count = 0
		}
		if use != unusedStream {
			return 0, err
		}
	}
	n := 0
	for d.Count > 0 && n < limit {
		done, err := c.eraseParts(ctx, d, limit-n, len(d.Ticket) != 0)
		n += done
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// Never schedule a long series of deletes solely on a signed count.
// A ticket replayed after completion can outlive the private cursor.
// If part zero is gone, retire *only* the ticket and only after a
// complete listing of that stream also confirms that nothing remains.
func (c *Client) checkExtent(ctx context.Context, d *discard) error {
	if d.Count <= AutoDeletes {
		return nil
	}
	base := prefix(d.Scope, d.Stream)
	first, err := c.remote.Get(ctx, part(base, 0))
	if errors.Is(err, ErrAbsent) {
		names, listErr := c.remote.List(ctx, base+"-")
		if listErr != nil {
			return errors.Join(ErrIncomplete, listErr)
		}
		if len(names) == 0 {
			d.Count = 0
			return nil
		}
	}
	if err != nil || len(first) < ChunkSize {
		return errors.Join(ErrIncomplete, err)
	}
	return nil
}

// Only advance past acknowledged deletes or definitive absence. A partial
// batch can be replayed from its original high ordinal after a restart.
func (c *Client) eraseParts(ctx context.Context, d *discard, limit int, preserveFirst bool) (int, error) {
	size := min(limit, 512, int(min(d.Count, 512)))
	base := prefix(d.Scope, d.Stream)
	if bulk, ok := c.remote.(batchDeleter); ok && size > 1 {
		// A bulk delete can partially succeed out of order. A successor
		// needs part zero to validate an unfinished large cancellation.
		if preserveFirst && uint64(size) == d.Count {
			size--
		}
		keys := make([]string, size)
		for i := range keys {
			keys[i] = part(base, d.Count-1-uint64(i))
		}
		if err := bulk.DeleteParts(ctx, keys); err != nil {
			return 0, err
		}
		d.Count -= uint64(size)
		return size, nil
	}
	for i := range size {
		err := c.remote.Delete(ctx, part(base, d.Count-1))
		if err != nil && !errors.Is(err, ErrAbsent) {
			return i, err
		}
		d.Count--
	}
	return size, nil
}
