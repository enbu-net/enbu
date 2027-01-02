package next

import "slices"

const (
	scheduleName   = "maintenance"
	scheduleDomain = "enbu.next.maintenance.1"
)

// A bounded set of scheduling hints, not authority to publish or delete.
// Keep them separate so a tick never rewrites all pending upload drafts.
type servicePlan struct {
	_          struct{} `cbor:",toarray"`
	Genesis    ID
	Previous   Scope
	LastRetry  ID
	Idle       map[Scope]idleState
	Protecting map[Scope]bool
}

type idleState struct {
	_      struct{} `cbor:",toarray"`
	Anchor ID
	Count  int
	Ticks  int
	Age    int
}

func (c *Client) loadPlan() {
	var plan servicePlan
	// Without the hints, start another round using the verified control.
	if c.readLocal(scheduleName, scheduleDomain, &plan) == nil && plan.Genesis == c.Genesis() {
		c.schedule = plan
		c.protecting = plan.Protecting
	}
}

func (c *Client) savePlan() error {
	if !c.planDirty {
		return nil
	}
	c.schedule.Genesis = c.Genesis()
	c.schedule.Protecting = c.protecting
	if err := c.writeLocal(scheduleName, scheduleDomain, &c.schedule); err != nil {
		return err
	}
	c.planDirty = false
	return nil
}

func (c *Client) nextService() (Scope, bool) {
	// A failed send should not cause its inbox to be closed prematurely,
	// and it must not block work in any other environment.
	wait := make(map[Scope]bool)
	for _, q := range c.state.Outbox {
		if q.Attempted && !q.Sent && q.Anchor == c.pinned.Scopes[q.Scope] {
			wait[q.Scope] = true
		}
	}
	scopes := ordered(c.pinned.Scopes)
	start := slices.Index(scopes, c.schedule.Previous) + 1
	for i := range scopes {
		s := scopes[(start+i)%len(scopes)]
		if wait[s] {
			continue
		}
		if len(scopes) > 1 && c.schedule.Previous != s {
			c.schedule.Previous = s
			c.planDirty = true
		}
		return s, true
	}
	return Scope{}, false
}

func (c *Client) quiet(v *view, n int) bool {
	last, known := c.schedule.Idle[v.scope]
	if n == 0 {
		if known {
			delete(c.schedule.Idle, v.scope)
			c.planDirty = true
		}
		return false
	}
	x := idleState{Anchor: v.anchor, Count: n, Ticks: 1, Age: 1}
	if last.Anchor == v.anchor {
		x.Age = min(OpenTicks, last.Age+1)
	}
	if last.Anchor == v.anchor && last.Count == n {
		x.Ticks = min(IdleTicks, last.Ticks+1)
	}
	if x != last {
		if c.schedule.Idle == nil {
			c.schedule.Idle = make(map[Scope]idleState)
		}
		c.schedule.Idle[v.scope] = x
		c.planDirty = true
	}
	// A slow but steady stream of edits must not keep an inbox open.
	return x.Ticks == IdleTicks || x.Age == OpenTicks
}
