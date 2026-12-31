package next

import (
	"context"
	"errors"
	"slices"
)

// Work per active client tick. No server or scheduled job has group keys.
const (
	CutThreshold = 512
	AutoDeletes  = 512
	AutoParts    = 256
	IdleTicks    = 8
	OpenTicks    = 40
)

type Maintenance struct {
	Deleted  int
	Retried  int
	Advanced bool
	More     bool
	// Withheld changes were left out of a published checkpoint.
	Withheld []Withheld
}

// Only retry the exact signed bytes of an operation explicitly sent by
// the user. Staged edits, old anchors and interrupted source reads wait.
func (c *Client) retrySent(ctx context.Context, m *Maintenance) error {
	var issues error
	outbox := c.state.Outbox
	start := slices.IndexFunc(outbox, func(q *queued) bool { return q.ID == c.schedule.LastRetry }) + 1
	attempts := 0
	for i := range outbox {
		q := outbox[(start+i)%len(outbox)]
		if !q.Attempted || q.Sent || q.Anchor != c.pinned.Scopes[q.Scope] {
			continue
		}
		if attempts == 4 {
			m.More = true
			break
		}
		attempts++
		if c.schedule.LastRetry != q.ID {
			c.schedule.LastRetry = q.ID
			c.planDirty = true
		}
		if err := c.deliver(ctx, q.ID, true); err != nil {
			issues = errors.Join(issues, err)
			m.More = true
			if errors.Is(err, ErrFork) || ctx.Err() != nil {
				break
			}
			continue
		}
		m.Retried++
	}
	return issues
}

func (c *Client) Maintain(ctx context.Context) (Maintenance, error) {
	return c.maintain(ctx, false)
}

// MaintainOwner runs a single automatic tick only for the current owner.
// A long-lived process must check again after every authority refresh.
func (c *Client) MaintainOwner(ctx context.Context) (Maintenance, error) {
	return c.maintain(ctx, true)
}

func (c *Client) maintain(ctx context.Context, ownerOnly bool) (Maintenance, error) {
	var m Maintenance
	if err := c.refresh(ctx); err != nil {
		return m, err
	}
	if ownerOnly && !same(c.card, c.pinned.Owner) {
		return m, ErrDenied
	}
	issues := c.cleanUp(ctx, &m)
	if !errors.Is(issues, ErrFork) && ctx.Err() == nil {
		issues = errors.Join(issues, c.retrySent(ctx, &m))
	}
	if !errors.Is(issues, ErrFork) && ctx.Err() == nil {
		issues = errors.Join(issues, c.service(ctx, &m))
	}
	m.Withheld = c.TakeWithheld()
	return m, errors.Join(issues, ctx.Err(), c.savePlan())
}

func (c *Client) cleanUp(ctx context.Context, m *Maintenance) error {
	owner := same(c.card, c.pinned.Owner)
	limit := AutoDeletes
	if owner {
		limit /= 2
	} else if len(c.state.Abandoned) == 0 {
		// Refresh has settled every attempted publication. Drain prior
		// cancellations before queuing the former owner's unpublished work.
		if err := c.discardWork(c.state.Rewrite, nil); err != nil {
			return err
		}
	}
	n, cleanupErr := c.SweepCancelled(ctx, limit)
	cleanupErr = errors.Join(cleanupErr, c.cleanupPrepared(ctx))
	m.Deleted = n
	m.More = c.CleanupRemaining() != 0 || !owner && len(c.state.Rewrite) != 0
	if !owner || errors.Is(cleanupErr, ErrFork) || ctx.Err() != nil {
		return cleanupErr
	}
	n, delegatedMore, delegatedErr := c.sweepDelegated(ctx, (AutoDeletes-m.Deleted)/2)
	m.Deleted += n
	m.More = m.More || delegatedMore
	issues := errors.Join(cleanupErr, delegatedErr)
	if c.state.Sweep.Number <= c.pinned.Number && !errors.Is(issues, ErrFork) && ctx.Err() == nil {
		removed, more, err := c.Prune(ctx, AutoDeletes-m.Deleted)
		m.Deleted += removed
		m.More = m.More || more
		issues = errors.Join(issues, err)
	}
	return issues
}

func (c *Client) service(ctx context.Context, m *Maintenance) error {
	err := c.checkReceipts(ctx, m)
	if !same(c.card, c.pinned.Owner) || errors.Is(err, ErrFork) || ctx.Err() != nil {
		return err
	}
	return errors.Join(err, c.serviceNext(ctx, m))
}

func (c *Client) serviceNext(ctx context.Context, m *Maintenance) error {
	s, ok := c.nextService()
	if !ok {
		m.More = true
		return nil
	}
	n0 := c.pinned.Number
	err := c.serviceScope(ctx, s)
	advanced := n0 != c.pinned.Number
	m.Advanced = m.Advanced || advanced
	m.More = m.More || advanced || len(c.state.Rewrite) > 0
	return err
}

func (c *Client) serviceScope(ctx context.Context, s Scope) error {
	v, err := c.readRoot(ctx, s)
	if err != nil {
		return err
	}
	defer v.close()
	if v.snap.Rotation.due(c.clock.Now().Unix()) {
		return c.StartRekey(ctx, s, v.anchor)
	}
	if v.snap.Rotation.Active {
		err = c.RekeyStep(ctx, s, AutoParts)
		if errors.Is(err, ErrMissing) {
			return c.Cut(ctx, s)
		}
		if err != nil {
			return err
		}
		if c.pinned.Scopes[s] != v.anchor {
			return nil
		}
	}
	names, err := c.remote.List(ctx, inbox(v.anchor))
	if err != nil && !errors.Is(err, ErrLimit) {
		return err
	}
	if len(names) >= CutThreshold || errors.Is(err, ErrLimit) || c.quiet(v, len(names)) {
		return c.Cut(ctx, s)
	}
	return c.acknowledge(ctx, v)
}

// A newly removed reader can leave work before the first part is copied.
// Remember active scopes observed by this owner, including across UI switches.
func (c *Client) trackProtection(v *view) {
	if !same(c.card, c.pinned.Owner) || c.protecting[v.scope] == v.snap.Rotation.Active {
		return
	}
	c.planDirty = true
	if !v.snap.Rotation.Active {
		delete(c.protecting, v.scope)
	} else {
		if c.protecting == nil {
			c.protecting = make(map[Scope]bool)
		}
		c.protecting[v.scope] = true
	}
	// A cache write failure must not report an already published role
	// change as failed. Keep the dirty flag and retry on the next tick.
	_ = c.savePlan()
}

func (c *Client) Unfinished() bool {
	if len(c.protecting) > 0 && same(c.card, c.pinned.Owner) {
		return true
	}
	return c.state.Upload != nil || len(c.state.Outbox) != 0 || len(c.state.Proposal) != 0 || len(c.state.Abandoned) != 0 || len(c.state.Rewrite) > 0
}

func (c *Client) checkReceipts(ctx context.Context, m *Maintenance) error {
	scopes := map[Scope]bool{}
	for _, q := range c.state.Outbox {
		if q.Anchor != c.pinned.Scopes[q.Scope] {
			scopes[q.Scope] = true
		}
	}
	before := len(c.state.Outbox)
	var issues []error
	for _, scope := range ordered(scopes) {
		moved, err := c.settleScope(ctx, scope)
		m.Advanced = m.Advanced || moved
		if err != nil {
			issues = append(issues, err)
			if errors.Is(err, ErrFork) || ctx.Err() != nil {
				break
			}
		}
	}
	m.Advanced = m.Advanced || before != len(c.state.Outbox)
	return errors.Join(issues...)
}
