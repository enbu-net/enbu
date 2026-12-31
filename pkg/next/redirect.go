package next

import (
	"context"
	"slices"
	"strings"
)

// The owner's pre-handover scan and the ticket PUT can cross. Wait
// for readback and a fresh head before retiring the author's intent.
// If authority changed, the next sweep readdresses the same stream.
func (c *Client) deliverCancellation(ctx context.Context, d *discard) error {
	if err := put(ctx, c.remote, cancelKey(d.Ticket), d.Ticket); err != nil {
		return err
	}
	if err := c.refresh(ctx); err != nil {
		return err
	}
	if c.recipientSet() != d.Audience {
		return ErrLate
	}
	return nil
}

func (c *Client) cancelAudience() []string {
	keys := make([]string, 1, 1+len(c.pinned.Guardians))
	keys[0] = c.pinned.Owner.Recipient
	for _, g := range c.pinned.Guardians {
		keys = append(keys, g.Recipient)
	}
	return keys
}

func (c *Client) recipientSet() ID { return hash([]byte(strings.Join(c.cancelAudience(), "\x00"))) }

// A writer may have been offline throughout a recovery change. Readdress
// its own unsent requests before PUT, retaining identical bytes on retry.
// This never restores the upload intent or publishes the discarded file.
func (c *Client) readdress(ctx context.Context) error {
	if !slices.ContainsFunc(c.state.Abandoned, func(d discard) bool { return len(d.Ticket) != 0 }) {
		return nil
	}
	if err := c.refresh(ctx); err != nil {
		return err
	}
	audience := c.recipientSet()
	st := c.state
	st.Abandoned = slices.Clone(st.Abandoned)
	changed := false
	for i := range st.Abandoned {
		d := &st.Abandoned[i]
		if len(d.Ticket) == 0 || d.Audience == audience {
			continue
		}
		t, err := c.openCancellation(d.Ticket)
		if err != nil {
			return err
		}
		if !same(t.Author, c.card) || t.Stream != d.Stream || t.Count < d.Count || t.Scope != d.Scope {
			return ErrInvalid
		}
		// A former owner may already have erased the tail of the stream.
		t.Count = d.Count
		d.Ticket, err = c.sealCancellation(t)
		if err != nil {
			return err
		}
		d.Audience = audience
		changed = true
	}
	if !changed {
		return nil
	}
	return c.save(&st)
}
