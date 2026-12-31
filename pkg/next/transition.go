package next

import (
	"context"
	"errors"
	"slices"

	envelope "github.com/enbu-net/enbu/pkg/age"
)

const forwardBatch = 32

// Older tickets cannot be opened by a recovery device added later, and an
// unconfirmed device must not receive them early. Record the obligation
// before publication, then readdress them under the new authority. Neither
// the queue nor a failure here can veto adding a recovery device.
func (c *Client) prepareForwarding(ctx context.Context, h *control) error {
	if !same(c.card, c.pinned.Owner) || len(h.Guardians) <= len(c.pinned.Guardians) {
		return ErrDenied
	}
	names, err := c.cancellationNames(ctx, cancelPrefix)
	if err != nil {
		// The pass also finds tickets that were not visible yet.
		names = nil
		if errors.Is(err, ErrFork) || ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
	}
	slices.Sort(names)
	cur := &cancellationCursor{Left: map[string]uint64{}}
	if err == nil {
		cur = c.cancellationProgress(names)
	}
	cur.Forwarding, cur.Readdressed = true, ""
	return c.writeLocal(cancelProgress, cancelProgressDomain, cur)
}

// The author's signature covers the content, not the envelope. The owner
// can therefore seal the same signed ticket again for today's recipients.
func (c *Client) forwardTickets(ctx context.Context, names []string, cur *cancellationCursor) ([]string, error) {
	start, found := slices.BinarySearch(names, cur.Readdressed)
	if found {
		start++
	}
	names = slices.Clone(names)
	end := min(len(names), start+forwardBatch)
	for i := start; i < end; i++ {
		old := names[i]
		name, err := c.forwardTicket(ctx, old)
		if err != nil {
			return nil, err
		}
		if left, ok := cur.Left[old]; ok && name != old {
			delete(cur.Left, old)
			cur.Left[name] = left
		}
		cur.Readdressed, names[i] = old, name
	}
	cur.Forwarding = end < len(names)
	slices.Sort(names)
	return slices.Compact(names), c.writeLocal(cancelProgress, cancelProgressDomain, cur)
}

func (c *Client) forwardTicket(ctx context.Context, name string) (string, error) {
	enc, err := c.remote.Get(ctx, name)
	if errors.Is(err, ErrAbsent) || errors.Is(err, ErrInvalid) || errors.Is(err, ErrLimit) {
		return name, nil
	}
	if err != nil {
		return "", err
	}
	if name != cancelKey(enc) {
		return name, nil
	}
	if _, err = c.openCancellation(enc); err != nil {
		// Untrusted, or for somebody else. Its sender readdresses it.
		return name, nil
	}
	raw, err := envelope.Decrypt(enc, c.keys.Identity)
	if err != nil {
		return "", err
	}
	defer clear(raw)
	enc, err = envelope.EncryptForPublicKeys(raw, c.cancelAudience())
	if err != nil {
		return "", err
	}
	if len(enc) > cancelLimit {
		return name, nil
	}
	next := cancelKey(enc)
	if err = put(ctx, c.remote, next, enc); err != nil {
		return "", err
	}
	// Without the delete, both envelopes name the same stream and the
	// second one to be swept finds nothing left.
	_ = c.remote.Delete(ctx, name)
	return next, nil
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
