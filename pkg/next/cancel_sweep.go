package next

import (
	"context"
	"errors"
	"slices"

	"filippo.io/age"
)

const (
	activeCancellations  = 256
	cancelWindow         = 8
	cancelProgress       = "cancel-progress"
	cancelProgressDomain = "enbu.next.cancel-progress.2"
)

// Forwarding marks an unfinished pass which readdresses older tickets to a
// larger set of recovery devices. Readdressed is the last name it handled.
type cancellationCursor struct {
	_           struct{} `cbor:",toarray"`
	Name        string
	Left        map[string]uint64
	Forwarding  bool
	Readdressed string
}

type ticket struct {
	name string
	*cancellation
}

// The deletion limit covers the whole tick, and a tick reads at most one
// window of tickets. Tickets by people outside the environment wait until
// no member's ticket in the window needs work. A malformed or stale item
// never authorizes any deletion, including deletion of the item itself.
// A bounded, signed cursor skips failed tickets on the next tick.
func (c *Client) sweepDelegated(ctx context.Context, limit int) (int, bool, error) {
	if limit <= 0 {
		return 0, true, nil
	}
	if !same(c.card, c.pinned.Owner) {
		return 0, false, ErrDenied
	}
	names, err := c.cancellationNames(ctx, cancelPrefix)
	if err != nil || len(names) == 0 {
		return 0, false, err
	}
	slices.Sort(names)
	cur := c.cancellationProgress(names)
	if cur.Forwarding {
		if names, err = c.forwardTickets(ctx, names, cur); err != nil {
			return 0, true, err
		}
	}
	w := &cancelSweep{Client: c, cur: cur, limit: limit}
	more, err := w.window(ctx, names)
	if w.done == len(names) {
		// Nothing is left that needs a position.
		return w.deleted, more, errors.Join(w.issues, err)
	}
	return w.deleted, more, errors.Join(w.issues, err, c.writeLocal(cancelProgress, cancelProgressDomain, cur))
}

type cancelSweep struct {
	*Client
	cur                  *cancellationCursor
	limit, deleted, done int
	issues               error
}

func (w *cancelSweep) window(ctx context.Context, names []string) (bool, error) {
	start, found := slices.BinarySearch(names, w.cur.Name)
	if found {
		start++
	}
	var outside []ticket
	var last string
	for i := range min(len(names), cancelWindow) {
		last = names[(start+i)%len(names)]
		t, err := w.readCancellation(ctx, last)
		if err != nil {
			if errors.Is(err, ErrFork) || ctx.Err() != nil {
				return true, err
			}
			// An old ticket may have been delivered during a change of
			// recovery devices. Leave it untouched. The sender resubmits
			// to the new audience. Do not fail every subsequent tick.
			if _, other := errors.AsType[*age.NoIdentityMatchError](err); !other {
				w.issues = errors.Join(w.issues, err)
			}
			continue
		}
		x := ticket{last, t}
		if !w.knownAuthor(t) {
			outside = append(outside, x)
			continue
		}
		if stop, err := w.erase(ctx, x); stop {
			return w.done < len(names), err
		}
	}
	for _, x := range outside {
		if stop, err := w.erase(ctx, x); stop {
			return w.done < len(names), err
		}
	}
	w.cur.Name = last
	return len(names) > cancelWindow, nil
}

// Reading the ticket has just verified the roster of its environment.
func (c *Client) knownAuthor(t *cancellation) bool {
	id, err := cardID(t.Author)
	return err == nil && c.roster != nil && c.roster.scope == t.Scope && c.roster.members[id] != nil
}

func (w *cancelSweep) erase(ctx context.Context, x ticket) (bool, error) {
	w.cur.Name = x.name
	n, more, err := w.eraseCancellation(ctx, x.cancellation, w.limit-w.deleted, w.cur)
	w.deleted += n
	if err != nil || more {
		return true, err
	}
	w.done++
	return w.deleted >= w.limit, nil
}

// Keep a bounded working set of large streams. The receipt itself stays
// remote until every part is confirmed. Losing the local cursor repeats
// idempotent work. It never grants authority to delete a different part.
func (c *Client) cancellationProgress(names []string) *cancellationCursor {
	var cur cancellationCursor
	if c.readLocal(cancelProgress, cancelProgressDomain, &cur) != nil || cur.Left == nil {
		return &cancellationCursor{Left: map[string]uint64{}}
	}
	for k := range cur.Left {
		if _, ok := slices.BinarySearch(names, k); !ok {
			delete(cur.Left, k)
		}
	}
	return &cur
}

func (c *Client) eraseCancellation(ctx context.Context, t *cancellation, limit int, cur *cancellationCursor) (int, bool, error) {
	if limit <= 0 {
		return 0, true, ErrLimit
	}
	name := cur.Name
	d := discard{Scope: t.Scope, Stream: t.Stream, Count: t.Count}
	if left, ok := cur.Left[name]; ok && left <= t.Count {
		d.Count = left
	} else if t.Count >= uint64(limit) || t.Count > AutoDeletes {
		if len(cur.Left) >= activeCancellations {
			return 0, true, nil
		}
		if err := c.checkExtent(ctx, &d); err != nil {
			return 0, true, err
		}
		if err := c.trimExtent(ctx, &d); err != nil {
			return 0, true, err
		}
	}
	n, err := c.eraseParts(ctx, &d, limit, t.Count > AutoDeletes)
	if err != nil || d.Count > 0 || n == limit {
		if d.Count < t.Count && (len(cur.Left) < activeCancellations || cur.Left[name] != 0) {
			cur.Left[name] = d.Count
		}
		return n, true, err
	}
	if err = c.remote.Delete(ctx, name); err != nil && !errors.Is(err, ErrAbsent) {
		if len(cur.Left) < activeCancellations {
			cur.Left[name] = 0
		}
		return n, true, err
	}
	delete(cur.Left, name)
	return n + 1, false, nil
}
