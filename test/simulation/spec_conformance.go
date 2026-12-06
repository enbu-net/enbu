package simulation

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// The properties of spec/control.qnt, checked on every Control DAG a world
// left in storage: the model checker reaches a few Controls among three
// devices, the simulation reaches long histories with faults, storage moves
// and foundings again, and both must satisfy the same safety. The checks are
// written again from the model, not from pkg/wsp: who reads, who is an
// admin, the merge base and which branches stand, under the default policy.
// A Control whose policy, or an ancestor's, is not the default one is left
// out, as the model knows only the default policy.

// specNode is what spec/control.qnt keeps for one Control: its ancestors and
// the ghost sets approved (devices an admin approved on some path from a
// genesis) and granted (per resource, devices a reader let read).
type specNode struct {
	c        *wsp.Verified
	modeled  bool
	anc      map[digest.Digest]bool
	approved map[signing.DeviceID]bool
	granted  map[string]map[signing.DeviceID]bool
}

// specDAG is one verified Control DAG with the nodes built so far.
type specDAG struct {
	view      *wsp.ControlView
	resources []string
	nodes     map[digest.Digest]*specNode
}

// specAdmin reports whether device may change the policy of c under the
// default policy: a principal with the workspace role admin.
func specAdmin(c *wsp.Control, device signing.DeviceID) bool {
	return modelPrincipal(c, device) && bound(c, device, "admin", "")
}

func specReaders(c *wsp.Control, resource string) []signing.DeviceID {
	var out []signing.DeviceID
	for _, p := range c.Principals {
		if modelReads(c, p.ID, resource) {
			out = append(out, p.ID)
		}
	}
	return out
}

// checkSpec checks every Control DAG in every storage location the world
// used, from every genesis there of a workspace a device names.
func (w *World) checkSpec(ctx context.Context) error {
	workspaces := map[string]bool{}
	for _, d := range w.Devices {
		if cfg, err := config.LoadProjectFrom(d.App.RepositoryDir); err == nil {
			workspaces[cfg.WorkspaceID] = true
		}
	}
	for _, url := range slices.Sorted(maps.Keys(w.locations)) {
		if err := checkSpecIn(ctx, w.locations[url], slices.Sorted(maps.Keys(workspaces))); err != nil {
			return fmt.Errorf("storage %s: %w", url, err)
		}
	}
	return nil
}

func checkSpecIn(ctx context.Context, store storage.Store, workspaces []string) error {
	revs, err := store.Discover(ctx, storage.KindControl, "")
	if err != nil {
		return err
	}
	for _, rev := range revs {
		blob, err := store.FetchHead(ctx, storage.KindControl, "", rev)
		if err != nil {
			return err
		}
		for _, ws := range workspaces {
			if _, err := wsp.VerifyGenesis(ws, blob, rev); err != nil {
				continue
			}
			view, err := wsp.LoadControl(ctx, store, ws, rev, nil)
			if err != nil {
				return fmt.Errorf("genesis %s: %w", rev, err)
			}
			if err := newSpecDAG(view).check(); err != nil {
				return fmt.Errorf("genesis %s: %w", rev, err)
			}
		}
	}
	return nil
}

func newSpecDAG(view *wsp.ControlView) *specDAG {
	resources := map[string]bool{byzantineProbe: true}
	for _, rev := range view.Digests() {
		c, _ := view.Get(rev)
		for _, e := range c.Envs {
			resources[e.Resource] = true
		}
	}
	return &specDAG{view: view, resources: slices.Sorted(maps.Keys(resources)), nodes: map[digest.Digest]*specNode{}}
}

func (d *specDAG) check() error {
	for _, rev := range d.view.Digests() {
		n := d.node(rev)
		if !n.modeled {
			continue
		}
		if err := d.checkNode(n); err != nil {
			return &Violation{Kind: "spec/" + err.kind, Detail: fmt.Errorf("control %s by %s: %w", rev, n.c.Author, err.detail)}
		}
	}
	return nil
}

// node builds the model's node for rev after those of its parents (addNode).
func (d *specDAG) node(rev digest.Digest) *specNode {
	if n := d.nodes[rev]; n != nil {
		return n
	}
	c, _ := d.view.Get(rev)
	n := &specNode{c: c, modeled: defaultPolicy(c), anc: map[digest.Digest]bool{rev: true}, approved: map[signing.DeviceID]bool{}, granted: map[string]map[signing.DeviceID]bool{}}
	for _, r := range d.resources {
		n.granted[r] = map[signing.DeviceID]bool{}
	}
	d.nodes[rev] = n
	if len(c.Parents) == 0 {
		for _, p := range c.Principals {
			n.approved[p.ID] = true
		}
		for _, r := range d.resources {
			for _, id := range specReaders(&c.Control, r) {
				n.granted[r][id] = true
			}
		}
		return n
	}
	for _, p := range c.Parents {
		pn := d.node(p)
		n.modeled = n.modeled && pn.modeled
		maps.Copy(n.anc, pn.anc)
		maps.Copy(n.approved, pn.approved)
		for _, r := range d.resources {
			maps.Copy(n.granted[r], pn.granted[r])
		}
	}
	if len(c.Parents) == 1 {
		d.addOwn(n, &d.node(c.Parents[0]).c.Control)
	}
	return n
}

// addOwn adds what a single parent's admin approved and its reader granted.
func (d *specDAG) addOwn(n *specNode, parent *wsp.Control) {
	c := &n.c.Control
	if specAdmin(parent, c.Author) {
		for _, p := range c.Principals {
			if !modelPrincipal(parent, p.ID) {
				n.approved[p.ID] = true
			}
		}
	}
	for _, r := range d.resources {
		if !modelReads(parent, c.Author, r) {
			continue
		}
		for _, id := range specReaders(c, r) {
			if !modelReads(parent, id, r) {
				n.granted[r][id] = true
			}
		}
	}
}

type specFailure struct {
	kind   string
	detail error
}

func failed(kind, format string, args ...any) *specFailure {
	return &specFailure{kind: kind, detail: fmt.Errorf(format, args...)}
}

// checkNode checks governed, membersApproved, readersGranted and, for a
// join, the properties of control.qnt and control_choice.qnt.
func (d *specDAG) checkNode(n *specNode) *specFailure {
	c := &n.c.Control
	if !slices.ContainsFunc(c.Principals, func(p wsp.Principal) bool { return specAdmin(c, p.ID) }) {
		return failed("governed", "no admin is left")
	}
	for _, p := range c.Principals {
		if !n.approved[p.ID] {
			return failed("members-approved", "%s is a principal no admin approved", p.ID)
		}
	}
	for _, r := range d.resources {
		for _, id := range specReaders(c, r) {
			if !n.granted[r][id] {
				return failed("readers-granted", "%s reads %s, which no reader let it", id, r)
			}
		}
	}
	if len(c.Parents) < 2 {
		return nil
	}
	return d.checkJoin(n)
}
