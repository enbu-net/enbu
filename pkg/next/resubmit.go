package next

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"slices"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// The owner can close an inbox just after an editor confirmed a new entry
// there. The editor was told that sharing succeeded, so its own device
// carries the edit into the current inbox. This needs positive evidence
// that the closed inbox excluded the edit, and the identical audience.
// A held, stopped or never confirmed edit always waits for a person.

var errGone = errors.New("every deleted version is already gone")

// moved follows edits which this process has signed again.
func (c *Client) moved(id ID) ID {
	for range len(c.replaced) {
		next, ok := c.replaced[id]
		if !ok {
			break
		}
		id = next
	}
	return id
}

func (v *view) resubmittable(id DeviceID, q *queued) bool {
	return q.Scope == v.scope && q.Anchor != v.anchor && q.Access == v.access && q.Access != (ID{}) &&
		(q.Confirmed || q.Attempted) && v.canWrite(id) && v.evidence(q.Anchor) && !slices.Contains(v.snap.Refused, q.ID)
}

// settleScope needs only the root unless an edit has to move.
func (c *Client) settleScope(ctx context.Context, s Scope) (bool, error) {
	v, err := c.readRoot(ctx, s)
	if errors.Is(err, ErrDenied) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer v.close()
	if err = c.acknowledge(ctx, v); err != nil {
		return false, err
	}
	search, move := false, false
	for _, q := range c.state.Outbox {
		if q.Scope != s || q.Anchor == v.anchor {
			continue
		}
		move = move || v.resubmittable(c.id, q)
		search = search || q.Confirmed && !v.evidence(q.Anchor) && !c.searched[q.ID]
	}
	if !search && !move {
		return false, nil
	}
	full, err := c.readView(ctx, s)
	if err != nil {
		return false, err
	}
	defer full.close()
	n, err := c.resubmit(ctx, full)
	return n > 0, err
}

// confirmed distinguishes an entry with a lost reply from one which never
// arrived. Only a request that reached storage was an accepted share.
func (c *Client) confirmed(ctx context.Context, q *queued) (bool, error) {
	if q.Confirmed {
		return true, nil
	}
	raw, err := c.remote.Get(ctx, entryKey(q.Anchor, q.Route, q.ID))
	if errors.Is(err, ErrAbsent) {
		return false, nil
	}
	return err == nil && bytes.Equal(raw, q.Raw), err
}

// resubmit requires a complete view whose receipts were already matched.
// All related edits of this device move in one durable journal update. The
// closed inbox can never apply an old record, so a crash cannot publish
// the same edit twice. Delivery continues through the ordinary retry.
func (c *Client) resubmit(ctx context.Context, v *view) (int, error) {
	if err := c.releaseVisible(v); err != nil {
		return 0, err
	}
	replaced := map[ID]ID{}
	var sent []ID
	var dropped, old []*queued
	st := c.state
	st.Outbox = make([]*queued, 0, len(c.state.Outbox))
	for _, q := range c.state.Outbox {
		if !v.resubmittable(c.id, q) {
			st.Outbox = append(st.Outbox, q)
			continue
		}
		yes, err := c.confirmed(ctx, q)
		if err != nil {
			return 0, err
		}
		var fresh *queued
		if yes {
			fresh, err = c.signAgain(v, q, replaced)
		}
		switch {
		case !yes || errors.Is(err, ErrLate):
			st.Outbox = append(st.Outbox, q)
		case errors.Is(err, errGone):
			dropped = append(dropped, q)
		case err != nil:
			return 0, err
		default:
			st.Outbox = append(st.Outbox, fresh)
			old, sent = append(old, q), append(sent, fresh.ID)
			replaced[q.ID] = fresh.ID
		}
	}
	if len(sent)+len(dropped) == 0 {
		return 0, nil
	}
	if err := c.save(&st); err != nil {
		return 0, err
	}
	return len(sent) + len(dropped), c.finishResubmit(ctx, replaced, sent, dropped, old)
}

func (c *Client) finishResubmit(ctx context.Context, replaced map[ID]ID, sent []ID, dropped, old []*queued) error {
	if c.replaced == nil {
		c.replaced = map[ID]ID{}
	}
	maps.Copy(c.replaced, replaced)
	for _, q := range old {
		clear(q.Draft)
	}
	var issues error
	for _, q := range dropped {
		issues = errors.Join(issues, c.clean(q))
	}
	issues = errors.Join(issues, c.followCopies(replaced))
	for _, id := range sent {
		err := c.deliver(ctx, id, true)
		// Another checkpoint restarts from its own evidence next time.
		if errors.Is(err, ErrLate) || errors.Is(err, ErrMissing) && c.moved(id) != id {
			continue
		}
		issues = errors.Join(issues, err)
		if errors.Is(err, ErrFork) || ctx.Err() != nil {
			break
		}
	}
	return issues
}

// signAgain keeps the original values, streams and atomic grouping. It
// observes only versions which are still current. A concurrent update
// therefore becomes a visible conflict and is never replaced unseen.
func (c *Client) signAgain(v *view, q *queued, replaced map[ID]ID) (*queued, error) {
	ch, err := wire.DecodeChangesPayload(q.Draft, budget())
	if err != nil {
		return nil, ErrLate
	}
	defer clearEdits(ch.Edits)
	kept := make([]wire.Edit, 0, len(ch.Edits))
	for _, e := range ch.Edits {
		if err := checkStream(v.scope, c.id, v.snap.Rotation.Generation, e.Value); err != nil {
			return nil, ErrLate
		}
		e.Observed = v.stillObserved(e.Observed, replaced)
		if e.Base != nil {
			e.Base = nil
			if e.Value == nil && len(e.Observed) == 1 {
				e.Base = &e.Observed[0]
			}
		}
		// Every version this deletion had seen is already gone.
		if e.Value == nil && len(e.Observed) == 0 {
			continue
		}
		kept = append(kept, e)
	}
	if len(kept) == 0 {
		return nil, errGone
	}
	ch.Edits, ch.ObservedAnchor = kept, anchor(v.anchor)
	fresh := &queued{Scope: q.Scope, Anchor: v.anchor, Access: v.access, Parts: q.Parts, Attempted: true, Confirmed: true}
	return fresh, c.sealChange(v, fresh, ch)
}

func (v *view) stillObserved(observed []wire.VersionID, replaced map[ID]ID) []wire.VersionID {
	out := make([]wire.VersionID, 0, len(observed))
	for _, k := range observed {
		if id, ok := replaced[ID(k.Commit)]; ok {
			k.Commit = wire.StatementID(id)
		} else if v.live[k] == nil {
			continue
		}
		out = append(out, k)
	}
	slices.SortFunc(out, order)
	return out
}

// Expired receipts alone cannot distinguish an accepted edit from a lost
// one. A version that is still current is direct proof of acceptance.
func (c *Client) releaseVisible(v *view) error {
	visible := map[ID]bool{}
	for k := range v.live {
		visible[ID(k.Commit)] = true
	}
	if c.searched == nil {
		c.searched = map[ID]bool{}
	}
	var released []*queued
	st := c.state
	st.Outbox = nil
	for _, q := range c.state.Outbox {
		if q.Scope == v.scope && q.Anchor != v.anchor {
			c.searched[q.ID] = true
			if visible[q.ID] {
				released = append(released, q)
				continue
			}
		}
		st.Outbox = append(st.Outbox, q)
	}
	if len(released) == 0 {
		return nil
	}
	if err := c.save(&st); err != nil {
		return err
	}
	var issues error
	for _, q := range released {
		issues = errors.Join(issues, c.clean(q))
	}
	return issues
}

// Keep a local file linked to the version its own edit became. A failure
// here only makes the next comparison ask for an explicit choice.
func (c *Client) followCopies(replaced map[ID]ID) error {
	if len(replaced) == 0 {
		return nil
	}
	refs, err := c.copyIndex()
	if err != nil {
		return err
	}
	changed := false
	for _, r := range refs {
		id, ok := replaced[r.Version]
		if !ok {
			continue
		}
		b, err := c.readCopy(r)
		if errors.Is(err, ErrAbsent) {
			continue
		}
		if err != nil {
			return err
		}
		b.Version, r.Version = id, id
		err = c.writeLocal(r.filename(), copyDomain, b)
		clear(b.Text)
		if err != nil {
			return err
		}
		changed = true
	}
	if !changed {
		return nil
	}
	return c.writeLocal(copyIndexName, copyIndexDomain, refs)
}
