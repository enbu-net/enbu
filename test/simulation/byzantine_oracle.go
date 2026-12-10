package simulation

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// byzantineOracle is what a Byzantine walk knows between steps: the Control
// DAG as storage holds it after device 0 joined its forks, and the Controls
// whose change it already judged.
type byzantineOracle struct {
	resource string
	view     *wsp.ControlView
	head     *wsp.Verified
	// heads are the Control heads after each step so far, oldest first.
	heads   []*wsp.Verified
	checked map[digest.Digest]bool
	// forged are the key bundles devices 1 and 2 published, whose keys
	// they know.
	forged map[digest.Digest]bool
}

// byzantineProbe is an environment no Control of a walk lists: what the
// policy says about it is what it says about every environment not listed.
const byzantineProbe = "secrets/never-listed"

// bound reports whether c gives device the role, for env or the workspace.
func bound(c *wsp.Control, device signing.DeviceID, role, env string) bool {
	return slices.Contains(c.Bindings, wsp.Binding{Device: device, Role: role, Env: env})
}

// modelReads is who reads resource under c by the default policy, written
// out again without Rego: a member unless the environment is restricted, and
// its viewers and editors.
func modelReads(c *wsp.Control, device signing.DeviceID, resource string) bool {
	return modelWrites(c, device, resource) || modelPrincipal(c, device) && bound(c, device, "viewer", resource)
}

func modelWrites(c *wsp.Control, device signing.DeviceID, resource string) bool {
	env, _ := c.Env(resource)
	open := !slices.Contains(env.Labels, "restricted")
	return modelPrincipal(c, device) && (open && bound(c, device, "member", "") || bound(c, device, "editor", resource))
}

func modelPrincipal(c *wsp.Control, device signing.DeviceID) bool {
	_, ok := c.Principal(device)
	return ok
}

func defaultPolicy(c *wsp.Verified) bool { return bytes.Equal(c.Policy, policy.DefaultSource()) }

// judgeControls checks every Control the verifier accepted since the last
// step: a change gives a device an
// environment only when its author could read that environment before, and
// the join of a fork gives nothing no head gave.
func (o *byzantineOracle) judgeControls() error {
	for _, rev := range o.view.Digests() {
		if o.checked[rev] {
			continue
		}
		o.checked[rev] = true
		c, _ := o.view.Get(rev)
		// Device 1 may replace the policy on the Control where it still
		// read everything; the oracle models the default policy only, and
		// such a branch never reaches the head (byzantineInvariants).
		modeled := defaultPolicy(c)
		var parents []*wsp.Verified
		resources := map[string]bool{o.resource: true, byzantineProbe: true}
		for _, e := range c.Envs {
			resources[e.Resource] = true
		}
		for _, p := range c.Parents {
			parent, ok := o.view.Get(p)
			if !ok {
				return fmt.Errorf("control %s was accepted without its parent %s", rev, p)
			}
			parents = append(parents, parent)
			modeled = modeled && defaultPolicy(parent)
			for _, e := range parent.Envs {
				resources[e.Resource] = true
			}
		}
		if len(parents) == 0 || !modeled {
			continue
		}
		for _, resource := range slices.Sorted(maps.Keys(resources)) {
			authorRead := len(parents) == 1 && modelReads(&parents[0].Control, c.Author, resource)
			for _, p := range c.Principals {
				if !modelReads(&c.Control, p.ID, resource) || authorRead {
					continue
				}
				if !slices.ContainsFunc(parents, func(parent *wsp.Verified) bool { return modelReads(&parent.Control, p.ID, resource) }) {
					return &Violation{Kind: "byzantine/widened", Detail: fmt.Errorf("control %s by %s (%d parents) lets %s read %s, which it could not read before and the author cannot read", rev, c.Author, len(parents), p.ID, resource)}
				}
			}
		}
	}
	return nil
}

func (w *World) byzantineInvariants(ctx context.Context, n int, o *byzantineOracle) error {
	cfg, err := config.LoadProjectFrom(w.Devices[0].App.RepositoryDir)
	if err != nil {
		return err
	}
	store := w.Devices[0].Store
	if o.view, err = wsp.LoadControl(ctx, store, cfg.WorkspaceID, digest.Digest(cfg.ControlGenesis), nil); err != nil {
		return err
	}
	if len(o.view.Heads) != 1 {
		return &Violation{Kind: "byzantine/fork-left", Detail: fmt.Errorf("step %d: %d Control heads after device 0 went on", n, len(o.view.Heads))}
	}
	o.head = o.view.Heads[0]
	o.heads = append(o.heads, o.head)
	if err := o.judgeControls(); err != nil {
		return fmt.Errorf("step %d: %w", n, err)
	}
	if !defaultPolicy(o.head) {
		return &Violation{Kind: "byzantine/policy", Detail: fmt.Errorf("step %d: the Control head %s holds a policy device 0 never set", n, o.head.Digest)}
	}
	// Devices 1 and 2 are never given anything by a device that reads it.
	for _, i := range []int{1, 2} {
		for _, resource := range []string{o.resource, byzantineProbe} {
			if modelReads(&o.head.Control, signing.DeviceID(w.Devices[i].ID), resource) {
				return &Violation{Kind: "byzantine/attacker-reads", Detail: fmt.Errorf("step %d: the Control head lets device %d read %s", n, i, resource)}
			}
		}
	}
	bundles, err := wsp.LoadKeys(ctx, store, o.view, cfg.WorkspaceID, o.resource)
	if err != nil {
		return err
	}
	if err := w.forgedKeysUnused(ctx, n, o, bundles); err != nil {
		return err
	}
	// The newest key is the newest one a reader made: a bundle of devices 1
	// and 2 lies beside it until a rotation chains it.
	own := maps.Clone(bundles)
	maps.DeleteFunc(own, func(rev digest.Digest, _ *wsp.VerifiedKeys) bool { return o.forged[rev] })
	heads := wsp.KeyHeads(own)
	if len(heads) != 1 {
		return &Violation{Kind: "byzantine/key-heads", Detail: fmt.Errorf("step %d: dev has %d key heads", n, len(heads))}
	}
	for i, d := range w.Devices {
		may := modelReads(&o.head.Control, signing.DeviceID(d.ID), o.resource)
		id, err := d.Keys.Load(ctx, cfg.WorkspaceID)
		if err != nil {
			return err
		}
		keys, err := reachableKeysIn(ctx, store, bundles, id.Identity)
		_ = id.Close()
		if err != nil {
			return err
		}
		if _, opens := keys[heads[0].Digest]; opens != may {
			return &Violation{Kind: "byzantine/key", Detail: fmt.Errorf("step %d: the newest key of dev opens for device %d: %v, it may read: %v", n, i, opens, may)}
		}
		// Devices 1 and 2 open the bundles they made themselves and nothing
		// else, ever.
		maps.DeleteFunc(keys, func(rev digest.Digest, _ []byte) bool { return o.forged[rev] })
		if (i == 1 || i == 2) && len(keys) != 0 {
			return &Violation{Kind: "byzantine/attacker-key", Detail: fmt.Errorf("step %d: device %d opens %d keys of dev that a reader made", n, i, len(keys))}
		}
		got, err := d.App.ListVariables(ctx, byzantineEnv, "")
		if te := w.Tape.Observe("operation", []any{"byzantine-read", []any{n, i}}, []any{got, ErrorCode(err)}); te != nil {
			return te
		}
		switch {
		case !may && (err == nil || len(got) != 0):
			return &Violation{Kind: "byzantine/read-allowed", Detail: fmt.Errorf("step %d: device %d read dev against the Control head: %v", n, i, got)}
		case may && err != nil:
			return &Violation{Kind: "byzantine/read-refused/" + ErrorCode(err), Detail: fmt.Errorf("step %d: device %d: %w", n, i, err)}
		case may && !maps.Equal(got, w.Model[byzantineEnv]):
			return &Violation{Kind: "byzantine/forged-value", Detail: fmt.Errorf("step %d: device %d reads %v, the writers wrote %v", n, i, got, w.Model[byzantineEnv])}
		}
	}
	return nil
}

// forgedKeysUnused requires that no revision of dev from devices 0, 3 and 4
// is sealed with a key devices 1 and 2 know: with one of their bundles, or
// with a bundle that extends one and so holds the same key.
func (w *World) forgedKeysUnused(ctx context.Context, n int, o *byzantineOracle, bundles map[digest.Digest]*wsp.VerifiedKeys) error {
	cfg, err := config.LoadProjectFrom(w.Devices[0].App.RepositoryDir)
	if err != nil {
		return err
	}
	known := func(rev digest.Digest) bool {
		for range len(bundles) + 1 {
			if o.forged[rev] {
				return true
			}
			k, ok := bundles[rev]
			if !ok || k.Extends == "" {
				return false
			}
			rev = k.Extends
		}
		return false
	}
	states, err := wsp.LoadStates(ctx, w.Devices[0].Store, o.view, cfg.WorkspaceID, o.resource)
	if err != nil {
		return err
	}
	for _, rev := range slices.Sorted(maps.Keys(states.States)) {
		st := states.States[rev]
		if author := string(st.Author); author != w.Devices[1].ID && author != w.Devices[2].ID && known(st.Keys) {
			return &Violation{Kind: "byzantine/forged-key-used", Detail: fmt.Errorf("step %d: revision %s of dev by %s is sealed with a key a device that may not read dev made", n, rev, st.Author)}
		}
	}
	return nil
}
