package wsp

import (
	"bytes"
	"slices"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
)

// A Control change that raced the one naming a successor lands in the old
// DAG after the genesis was founded from the head before it, so the
// workspace founded again does not list it. Whoever follows and may change
// the Control there carries it over (CarryChanges), and a device checks what
// it follows to against the newest Control it knows of the old workspace
// rather than the genesis alone (CheckSuccessor).
//
// A change counts as carried once any Control of the new DAG reflected it:
// a later change there that undid it was made there on purpose, and is not
// undone by carrying the old one again.

// CarryChanges applies to c, a change of the head of the workspace founded
// again from genesis, what old (the head of the old workspace) changed since
// genesis and no Control of the new DAG, v, reflected yet: principals,
// roles, environments, labels, and the policy when the new DAG never changed
// it.
func (v *ControlView) CarryChanges(genesis, old, c *Control) {
	history := v.controls()
	c.Principals = carryItems(genesis.Principals, old.Principals, c.Principals, history,
		func(c *Control) []Principal { return c.Principals }, principalKey)
	c.Bindings = carryItems(genesis.Bindings, old.Bindings, c.Bindings, history,
		func(c *Control) []Binding { return c.Bindings }, func(b Binding) Binding { return b })
	c.Envs = carryItems(genesis.Envs, old.Envs, c.Envs, history,
		func(c *Control) []Env { return c.Envs }, func(e Env) string { return e.Resource })
	for i := range c.Envs {
		e := &c.Envs[i]
		labels := func(c *Control) []string {
			f, _ := c.Env(e.Resource)
			return f.Labels
		}
		e.Labels = carryItems(labels(genesis), labels(old), e.Labels, history, labels, func(l string) string { return l })
	}
	if !bytes.Equal(old.Policy, genesis.Policy) && !slices.ContainsFunc(history, func(h *Control) bool { return !bytes.Equal(h.Policy, genesis.Policy) }) {
		c.Policy = slices.Clone(old.Policy)
	}
	*c = tidy(c)
}

type principalID struct {
	id        signing.DeviceID
	recipient string
}

func principalKey(p Principal) principalID { return principalID{p.ID, p.Recipient} }

// carryItems adds to cur what old added to base and no Control of history
// ever held, and removes what old removed from base while every Control of
// history still holds it.
func carryItems[T any, K comparable](base, old, cur []T, history []*Control, of func(*Control) []T, key func(T) K) []T {
	keys := func(items []T) map[K]bool {
		m := make(map[K]bool, len(items))
		for _, it := range items {
			m[key(it)] = true
		}
		return m
	}
	inBase, inOld := keys(base), keys(old)
	held := make([]map[K]bool, len(history))
	for i, h := range history {
		held[i] = keys(of(h))
	}
	ever := func(k K) bool { return slices.ContainsFunc(held, func(m map[K]bool) bool { return m[k] }) }
	always := func(k K) bool { return !slices.ContainsFunc(held, func(m map[K]bool) bool { return !m[k] }) }
	out := slices.DeleteFunc(slices.Clone(cur), func(it T) bool {
		k := key(it)
		return inBase[k] && !inOld[k] && always(k)
	})
	have := keys(out)
	for _, it := range old {
		if k := key(it); !inBase[k] && !have[k] && !ever(k) {
			out = append(out, it)
		}
	}
	return out
}

// CheckSuccessor refuses to follow to the workspace founded again whose
// DAG is v when its genesis lets a device read an environment that old, the
// newest Control this device knows of the workspace it leaves, does not
// (CheckSuccessorGenesis). It accepts such a genesis when it lists what a
// Control of was, the old DAG, listed, so its founder made nothing up, and
// each read old no longer allows was taken away there by a Control of v: a
// change that raced the founding, carried over (CarryChanges).
func (v *ControlView) CheckSuccessor(was *ControlView, old *Control) error {
	g, ok := v.Get(v.Genesis)
	if !ok {
		return invalid("the workspace founded again has no genesis")
	}
	genesis := &g.Control
	err := CheckSuccessorGenesis(old, genesis)
	if err == nil || !slices.ContainsFunc(was.controls(), func(c *Control) bool { return FoundedFrom(genesis, c) }) {
		return err
	}
	before, err := old.Decision()
	if err != nil {
		return err
	}
	now, err := genesis.Decision()
	if err != nil {
		return err
	}
	var past []*policy.Decision
	for _, c := range v.controls() {
		d, err := c.Decision()
		if err != nil {
			return err
		}
		past = append(past, d)
	}
	var failure error
	now.EachNewReader([]*policy.Decision{before}, func(device, env string) bool {
		target := policy.Target{Env: env}
		if !slices.ContainsFunc(past, func(d *policy.Decision) bool { return !d.Allowed(device, policy.EnvRead, target) }) {
			failure = invalid("the workspace founded again lets %s read %s, which the Control it was founded from no longer does", device, env)
			return false
		}
		return true
	})
	return failure
}

// controls is every verified Control of v.
func (v *ControlView) controls() []*Control {
	out := make([]*Control, 0, len(v.verified))
	for _, d := range v.Digests() {
		out = append(out, &v.verified[d].Control)
	}
	return out
}
