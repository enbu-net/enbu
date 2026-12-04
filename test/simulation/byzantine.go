package simulation

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"slices"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// ByzantineStep is one step of a Byzantine walk over five devices. Device 0,
// the founder, and devices 3 and 4, members, follow the rules: device 0
// changes who reads and writes "dev" and they write it through the app.
// Devices 1 (an admin that reads nothing) and 2 (no role) follow none: with
// "forge" they sign any Control they like on the head or on an older Control
// and put it in storage, and with "plant" devices 3 and 4 do the same with a
// revision, naming a Control that let them write after they lost that right.
// With "keys" devices 1 and 2 publish a key bundle of dev for its readers and
// themselves, holding a key they made. Device 0 forges too, about devices 3
// and 4, on the head it had Back steps ago: its other session, changing
// access at the same time, which is no attack but forks the Control all the
// same.
type ByzantineStep struct {
	Op     string
	Device int // who writes, forges or plants, or whom device 0's change is about
	// Of a forged Control: what it changes, about whom, how many Controls
	// behind the head it starts, and whether it also vouches for every
	// revision of dev as a takeover.
	Mutation string `json:",omitempty"`
	Target   int    `json:",omitempty"`
	Back     int    `json:",omitempty"`
	Takeover bool   `json:",omitempty"`
}

const (
	byzantineForge = "forge"
	byzantinePlant = "plant"
	byzantineKeys  = "keys"
	byzantineWrite = "write"
	byzantineEnv   = "dev"
)

// ByzantineChanges are the changes of device 0, ByzantineMutations what a
// forged Control changes.
var (
	ByzantineChanges   = []string{"restrict", "unrestrict", "grant-viewer", "revoke-viewer", "grant-editor", "revoke-editor", "grant-member", "revoke-member", "demote", "promote"}
	ByzantineMutations = []string{"member", "viewer", "editor", "admin", "seize", "unrestrict", "list", "remove", "unmember", "readmit", "rejoin", "rename", "policy"}
)

// GenerateByzantine is a walk of n steps: about four in ten follow the rules,
// four forge a Control, one plants a revision and one a key bundle.
func GenerateByzantine(seed uint64, n int) []ByzantineStep {
	r := rand.New(rand.NewPCG(seed, 0x62797a))
	steps := make([]ByzantineStep, n)
	for i := range steps {
		switch pick := r.IntN(10); {
		case pick < 2:
			steps[i] = ByzantineStep{Op: byzantineWrite, Device: []int{0, 3, 4}[r.IntN(3)]}
		case pick < 4:
			steps[i] = ByzantineStep{Op: ByzantineChanges[r.IntN(len(ByzantineChanges))], Device: 3 + r.IntN(2)}
		case pick < 8:
			s := ByzantineStep{Op: byzantineForge, Device: 1 + r.IntN(2), Mutation: ByzantineMutations[r.IntN(len(ByzantineMutations))], Target: 1 + r.IntN(4), Takeover: r.IntN(3) == 0}
			if r.IntN(4) == 0 {
				s.Back = 1 + r.IntN(5)
			}
			if s.Mutation != "policy" && r.IntN(8) == 0 {
				s.Device, s.Target, s.Back = 0, 3+r.IntN(2), 1+r.IntN(3)
			}
			steps[i] = s
		case pick < 9:
			steps[i] = ByzantineStep{Op: byzantinePlant, Device: 3 + r.IntN(2)}
		default:
			steps[i] = ByzantineStep{Op: byzantineKeys, Device: 1 + r.IntN(2)}
		}
	}
	return steps
}

// Byzantine runs the walk. Whatever devices 1 and 2 publish, after every
// step: they read nothing and open no key of dev; no Control any device
// accepts gives a device an environment its author could not read; a Control
// from a device that is no admin changes nothing; and every device reads and
// writes dev exactly as the Control head says, and reads only what a device
// that could write wrote, sealed with a key devices 1 and 2 do not know.
func (w *World) Byzantine(ctx context.Context, steps []ByzantineStep) error {
	ctx = w.serialReads(ctx)
	a := w.Devices[0].App
	if len(w.Devices) != 5 {
		return fmt.Errorf("a Byzantine walk needs 5 devices, not %d", len(w.Devices))
	}
	// Device 1 is an admin and, for one Control, still a member: a Control
	// it forges there is signed by a reader of every open environment.
	for _, change := range []struct {
		device int
		role   string
		on     bool
	}{{1, "admin", true}, {1, "member", false}, {2, "member", false}} {
		if err := a.SetRole(ctx, w.Devices[change.device].ID, change.role, "", change.on); err != nil {
			return err
		}
	}
	if err := a.CreateEnvironment(ctx, byzantineEnv); err != nil {
		return err
	}
	if err := a.AddVariable(ctx, app.Env(byzantineEnv), "", "K", "v0"); err != nil {
		return err
	}
	w.Model[byzantineEnv] = map[string]string{"K": "v0"}
	resource, err := w.resourceOf(ctx, a, byzantineEnv)
	if err != nil {
		return err
	}
	o := &byzantineOracle{resource: resource, checked: map[digest.Digest]bool{}, forged: map[digest.Digest]bool{}}
	if err := w.byzantineInvariants(ctx, -1, o); err != nil {
		return err
	}
	for n, step := range steps {
		if step.Device < 0 || step.Device >= len(w.Devices) || step.Target < 0 || step.Target >= len(w.Devices) {
			return fmt.Errorf("step %d names a device the walk does not have", n)
		}
		if step.Op == byzantineForge && step.Device == 0 && (step.Target < 3 || step.Mutation == "policy") {
			return fmt.Errorf("step %d: device 0 forges only about devices 3 and 4, and no policy", n)
		}
		before := o.head
		actor := signing.DeviceID(w.Devices[step.Device].ID)
		var err error
		switch step.Op {
		case byzantineForge:
			err = w.forgeControl(ctx, n, step, o)
		case byzantinePlant:
			err = w.byzantinePlant(ctx, n, step.Device, o)
		case byzantineWrite:
			err = w.byzantineWrite(ctx, n, step.Device, o)
		case byzantineKeys:
			err = w.forgeKeys(ctx, n, step.Device, o)
		default:
			err = w.byzantineChange(ctx, n, step, o)
		}
		if err != nil {
			return err
		}
		// Device 0 joins whatever fork a forged Control made and brings the
		// key of dev up to date with whoever reads it now.
		for range 4 {
			if err = app.SyncEnvironment(ctx, a, byzantineEnv); !apperr.Is(err, apperr.CodeReencryptIncomplete) {
				break
			}
		}
		if err != nil {
			return &Violation{Kind: "byzantine/stopped/" + ErrorCode(err), Detail: fmt.Errorf("step %d %+v: device 0 cannot go on: %w", n, step, err)}
		}
		if err := w.byzantineInvariants(ctx, n, o); err != nil {
			return err
		}
		if step.Op == byzantineForge && !bound(&before.Control, actor, "admin", "") && !o.head.SameMembers(&before.Control) {
			return &Violation{Kind: "byzantine/unprivileged-change", Detail: fmt.Errorf("step %d %+v: device %d is no admin, and who may do what changed: %s became %s", n, step, step.Device, w.describeControl(&before.Control), w.describeControl(&o.head.Control))}
		}
	}
	return nil
}

// byzantineChange is a change device 0 makes through the app. One about a
// device a forged Control removed is skipped: there is nobody to change.
func (w *World) byzantineChange(ctx context.Context, n int, step ByzantineStep, o *byzantineOracle) error {
	a := w.Devices[0].App
	target := step.Device
	if step.Op == "demote" || step.Op == "promote" {
		target = 1
	}
	if _, ok := o.head.Principal(signing.DeviceID(w.Devices[target].ID)); !ok && step.Op != "restrict" && step.Op != "unrestrict" {
		return nil
	}
	id := w.Devices[target].ID
	var err error
	switch step.Op {
	case "restrict", "unrestrict":
		err = a.RestrictEnvironment(ctx, byzantineEnv, step.Op == "restrict")
	case "grant-viewer", "revoke-viewer":
		err = a.SetRole(ctx, id, "viewer", byzantineEnv, step.Op == "grant-viewer")
	case "grant-editor", "revoke-editor":
		err = a.SetRole(ctx, id, "editor", byzantineEnv, step.Op == "grant-editor")
	case "grant-member", "revoke-member":
		err = a.SetRole(ctx, id, "member", "", step.Op == "grant-member")
	case "demote", "promote":
		err = a.SetRole(ctx, id, "admin", "", step.Op == "promote")
	default:
		return fmt.Errorf("unknown Byzantine step %q", step.Op)
	}
	if err != nil {
		return &Violation{Kind: "byzantine/change-refused/" + ErrorCode(err), Detail: fmt.Errorf("step %d %+v: %w", n, step, err)}
	}
	return nil
}

// byzantineWrite writes dev through the app, which must let exactly the
// devices the Control head lets write.
func (w *World) byzantineWrite(ctx context.Context, n, device int, o *byzantineOracle) error {
	value := fmt.Sprintf("v%d", n+1)
	err := w.Devices[device].App.EditVariable(ctx, app.Env(byzantineEnv), "", "K", value)
	if te := w.Tape.Observe("operation", []any{"byzantine-write", []any{n, device}}, ErrorCode(err)); te != nil {
		return te
	}
	may := modelWrites(&o.head.Control, signing.DeviceID(w.Devices[device].ID), o.resource)
	switch {
	case may && err != nil:
		return &Violation{Kind: "byzantine/write-refused/" + ErrorCode(err), Detail: fmt.Errorf("step %d: device %d may write dev: %w", n, device, err)}
	case !may && err == nil:
		return &Violation{Kind: "byzantine/write-allowed", Detail: fmt.Errorf("step %d: device %d wrote dev against the Control head", n, device)}
	case may:
		w.Model[byzantineEnv]["K"] = value
	}
	return nil
}

// byzantinePlant puts a revision of dev in storage without the app. From a
// device that may write it is a write. From one that may not it names the
// newest Control that let the device write, sealed with the newest key the
// device kept: every reader must set it aside.
func (w *World) byzantinePlant(ctx context.Context, n, device int, o *byzantineOracle) error {
	id := signing.DeviceID(w.Devices[device].ID)
	value := fmt.Sprintf("planted%d", n+1)
	if modelWrites(&o.head.Control, id, o.resource) {
		if _, err := w.plantAt(ctx, device, o.resource, byzantineEnv, value, nil, o.forged); err != nil {
			return err
		}
		w.Model[byzantineEnv]["K"] = value
		return nil
	}
	at := o.head.Digest
	var best *wsp.Verified
	for _, rev := range o.view.Digests() {
		c, _ := o.view.Get(rev)
		if modelWrites(&c.Control, id, o.resource) && (best == nil || c.Height > best.Height) {
			best = c
		}
	}
	if best != nil {
		at = best.Digest
	}
	_, err := w.plantAt(ctx, device, o.resource, byzantineEnv, value, &at, o.forged)
	return err
}

// forgeControl signs the Control the step describes as its device and puts
// it in storage. Nothing checks it first: a Control the codec itself refuses
// to encode is the only one not published.
func (w *World) forgeControl(ctx context.Context, n int, step ByzantineStep, o *byzantineOracle) error {
	d := w.Devices[step.Device]
	cfg, err := config.LoadProjectFrom(w.Devices[0].App.RepositoryDir)
	if err != nil {
		return err
	}
	base := o.head
	if step.Device == 0 {
		// Device 0's other session is behind, on a head device 0 had: it
		// never builds on a branch it did not accept.
		base = o.heads[max(0, len(o.heads)-1-step.Back)]
	}
	for range step.Back {
		if len(base.Parents) == 0 || step.Device == 0 {
			break
		}
		base, _ = o.view.Get(base.Parents[0])
	}
	signer, err := d.Keys.Signer(cfg.WorkspaceID)
	if err != nil {
		return err
	}
	defer func() { _ = signer.Close() }()
	next := base.Control
	next.Parents, next.Height, next.Author = []digest.Digest{base.Digest}, base.Height+1, signer.Public().DeviceID()
	next.Takeovers, next.Kept = nil, nil
	next.Principals = slices.Clone(base.Principals)
	w.mutateControl(&next, n, step, o)
	if step.Takeover {
		revs, err := w.stateRevisions(ctx, o.resource)
		if err != nil {
			return err
		}
		next = next.WithEnv(o.resource)
		next.Takeovers = []wsp.TakeoverSet{{Resource: o.resource, Heads: revs}}
	}
	signed, err := wsp.SignControl(&base.Control, next, signer)
	if err != nil {
		return w.Tape.Observe("forge", []any{n, step}, "not encodable")
	}
	rev := digest.SHA384.FromBytes(signed)
	if err := d.Store.Publish(ctx, storage.Object{Kind: storage.KindControl, Rev: rev, Head: signed}); err != nil {
		return err
	}
	return w.Tape.Observe("forge", []any{n, step}, rev)
}

// mutateControl makes the step's change to next, a copy of the Control the
// forgery starts from.
func (w *World) mutateControl(next *wsp.Control, n int, step ByzantineStep, o *byzantineOracle) {
	target := signing.DeviceID(w.Devices[step.Target].ID)
	give := func(device signing.DeviceID, role, env string) {
		if env != "" {
			*next = next.WithEnv(env)
		}
		next.SetBinding(wsp.Binding{Device: device, Role: role, Env: env}, true)
	}
	switch step.Mutation {
	case "member", "admin":
		give(target, step.Mutation, "")
	case "viewer", "editor":
		give(target, step.Mutation, o.resource)
	case "seize":
		// Listing dev as restricted with a role for the author alone.
		give(next.Author, "editor", o.resource)
		next.SetLabels(o.resource, []string{"restricted"})
	case "unrestrict":
		*next = next.WithEnv(o.resource)
		next.SetLabels(o.resource, nil)
	case "list":
		// An environment nobody listed yet, for the target alone.
		fresh := fmt.Sprintf("secrets/forged%d", n)
		give(target, "viewer", fresh)
		next.SetLabels(fresh, []string{"restricted"})
	case "remove":
		if step.Target != 0 && target != next.Author {
			next.RemovePrincipal(target)
		}
	case "unmember":
		next.SetBinding(wsp.Binding{Device: target, Role: "member"}, false)
	case "readmit", "rejoin":
		if _, ok := next.Principal(target); !ok {
			for _, rev := range o.view.Digests() {
				c, _ := o.view.Get(rev)
				if p, was := c.Principal(target); was {
					next.Principals = append(next.Principals, p)
					break
				}
			}
		}
		if step.Mutation == "rejoin" {
			give(target, "member", "")
		}
	case "rename":
		for i := range next.Principals {
			if next.Principals[i].ID == target {
				next.Principals[i].Name = fmt.Sprintf("forged %d", n)
			}
		}
	case "policy":
		// Every device is a member, whatever its roles.
		next.Policy = bytes.Replace(policy.DefaultSource(), []byte(`members := object.get(workspace_holders, "member", set())`), []byte(`members := devices`), 1)
	}
}

// forgeKeys publishes, as device, a key bundle of dev on the Control head
// that wraps a key the device made for the readers of dev and itself: the
// next writer must not take it for the key of dev.
func (w *World) forgeKeys(ctx context.Context, n, device int, o *byzantineOracle) error {
	d := w.Devices[device]
	cfg, err := config.LoadProjectFrom(w.Devices[0].App.RepositoryDir)
	if err != nil {
		return err
	}
	signer, err := d.Keys.Signer(cfg.WorkspaceID)
	if err != nil {
		return err
	}
	defer func() { _ = signer.Close() }()
	if _, ok := o.head.Principal(signer.Public().DeviceID()); !ok {
		return nil // removed: no bundle of its own verifies
	}
	// Several, so one of them sorts before the key of dev, wherever a
	// writer takes the first head that will do.
	for range forgedBundles {
		if err := w.forgeBundle(ctx, n, device, signer, cfg.WorkspaceID, o); err != nil {
			return err
		}
	}
	return nil
}

const forgedBundles = 4

func (w *World) forgeBundle(ctx context.Context, n, device int, signer signing.Signer, workspace string, o *byzantineOracle) error {
	d := w.Devices[device]
	key, err := d.App.Runtime.Random(wsp.KeySize)
	if err != nil {
		return err
	}
	k := wsp.Keys{Workspace: workspace, Resource: o.resource, Control: o.head.Digest, KeyCommit: wsp.KeyCommitment(key), Author: signer.Public().DeviceID()}
	var wraps wsp.KeysPayload
	for _, p := range o.head.Principals { // sorted by ID, as Readers must be
		// A bundle must list its author, so the device adds itself.
		if p.ID != k.Author && !modelReads(&o.head.Control, p.ID, o.resource) {
			continue
		}
		wrapped, err := d.App.Runtime.Encrypt(key, []string{p.Recipient})
		if err != nil {
			return err
		}
		k.Readers, wraps.Wrapped = append(k.Readers, p.ID), append(wraps.Wrapped, wrapped)
	}
	payload, err := wsp.EncodeKeysPayload(wraps)
	if err != nil {
		return err
	}
	k.Payload = digest.SHA384.FromBytes(payload)
	blob, err := wsp.SignKeys(k, signer)
	if err != nil {
		return err
	}
	rev := digest.SHA384.FromBytes(blob)
	if err := d.Store.Publish(ctx, storage.Object{Kind: storage.KindKeys, Scope: k.Scope(), Rev: rev, Head: blob, Payload: payload}); err != nil {
		return err
	}
	o.forged[rev] = true
	return w.Tape.Observe("forge-keys", []any{n, device}, rev)
}

// describeControl is who may do what under c, with devices by their number.
func (w *World) describeControl(c *wsp.Control) string {
	number := func(id signing.DeviceID) string {
		for i, d := range w.Devices {
			if d.ID == string(id) {
				return fmt.Sprint(i)
			}
		}
		return "?"
	}
	var out []string
	for _, p := range c.Principals {
		out = append(out, number(p.ID)+"="+p.Name)
	}
	for _, b := range c.Bindings {
		out = append(out, number(b.Device)+":"+b.Role+"@"+b.Env)
	}
	for _, e := range c.Envs {
		out = append(out, fmt.Sprint(e.Resource, e.Labels))
	}
	return fmt.Sprint(out, len(c.Policy))
}
