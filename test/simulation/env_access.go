package simulation

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// EnvAccessStep is one step of an EnvAccess walk: device 0, the founding
// admin, changes who may read or write the environment "dev", or Device
// writes it.
type EnvAccessStep struct {
	Op     string
	Device int
}

// EnvAccessOps are the steps a walk picks from.
var EnvAccessOps = []string{
	"restrict", "unrestrict",
	"grant-viewer", "revoke-viewer",
	"grant-editor", "revoke-editor",
	"grant-member", "revoke-member",
	"write", "plant",
}

// GenerateEnvAccess is a walk of n steps over devices 1 to devices-1.
func GenerateEnvAccess(seed uint64, devices, n int) []EnvAccessStep {
	r := rand.New(rand.NewPCG(seed, 0x656e76))
	steps := make([]EnvAccessStep, n)
	for i := range steps {
		steps[i] = EnvAccessStep{Op: EnvAccessOps[r.IntN(len(EnvAccessOps))], Device: 1 + r.IntN(devices-1)}
	}
	return steps
}

// envAccessModel is what the default policy decides, written out again
// without Rego so the walk checks the policy, the keys and the app against
// an independent account of who reads and writes.
type envAccessModel struct {
	restricted             bool
	member, viewer, editor map[int]bool
	// values are the values K of dev took, oldest first; readUpTo[i] is how
	// many of them device i could read (a reader reads the whole history
	// through the key chain), 0 for a device that never read dev.
	values   []string
	readUpTo map[int]int
}

// noteReaders records that each current reader read every value so far.
func (m *envAccessModel) noteReaders(devices int) {
	for i := range devices {
		if m.reads(i) {
			m.readUpTo[i] = len(m.values)
		}
	}
}

// exposedTo lists the devices that may not read dev now but read the value
// K holds now while they could.
func (m *envAccessModel) exposedTo(devices int) []int {
	var out []int
	for i := range devices {
		if !m.reads(i) && slices.Contains(m.values[:m.readUpTo[i]], m.values[len(m.values)-1]) {
			out = append(out, i)
		}
	}
	return out
}

func (m *envAccessModel) reads(i int) bool {
	return !m.restricted && m.member[i] || m.viewer[i] || m.editor[i]
}

func (m *envAccessModel) writes(i int) bool {
	return !m.restricted && m.member[i] || m.editor[i]
}

// EnvAccess runs a walk of role and restriction changes on "dev". After every
// step each device reads dev exactly when the model says it may, writes it
// exactly when the model says it may, the newest key opens for exactly the
// readers, and no data is written again by a change of access.
func (w *World) EnvAccess(ctx context.Context, steps []EnvAccessStep) error {
	ctx = wsp.WithSerialHeadReads(ctx)
	a := w.Devices[0].App
	if err := a.CreateEnvironment(ctx, "dev"); err != nil {
		return err
	}
	if err := a.AddVariable(ctx, app.Env("dev"), "", "K", "v0"); err != nil {
		return err
	}
	w.Model["dev"] = map[string]string{"K": "v0"}
	m := &envAccessModel{member: map[int]bool{}, viewer: map[int]bool{}, editor: map[int]bool{}, values: []string{"v0"}, readUpTo: map[int]int{}}
	for i := range w.Devices {
		m.member[i] = true
	}
	m.noteReaders(len(w.Devices))
	resource, err := w.resourceOf(ctx, a, "dev")
	if err != nil {
		return err
	}
	lastWriter := 0 // the device that signed dev's head
	for n, step := range steps {
		if step.Device < 1 || step.Device >= len(w.Devices) {
			return fmt.Errorf("step %d names device %d", n, step.Device)
		}
		d := w.Devices[step.Device].ID
		before, err := w.stateRevisions(ctx, resource)
		if err != nil {
			return err
		}
		role := func(name string, on bool, field map[int]bool) error {
			env := "dev"
			if name == "member" {
				env = ""
			}
			if err := a.SetRole(ctx, d, name, env, on); err != nil {
				return fmt.Errorf("step %d %s: %w", n, step.Op, err)
			}
			field[step.Device] = on
			return nil
		}
		switch step.Op {
		case "restrict", "unrestrict":
			on := step.Op == "restrict"
			if err := a.RestrictEnvironment(ctx, "dev", on); err != nil {
				return fmt.Errorf("step %d %s: %w", n, step.Op, err)
			}
			m.restricted = on
			if on {
				m.editor[0] = true // restricting keeps its author reading
			}
		case "grant-viewer", "revoke-viewer":
			err = role("viewer", step.Op == "grant-viewer", m.viewer)
		case "grant-editor", "revoke-editor":
			err = role("editor", step.Op == "grant-editor", m.editor)
		case "grant-member", "revoke-member":
			err = role("member", step.Op == "grant-member", m.member)
		case "write":
			value := fmt.Sprintf("v%d", n+1)
			werr := w.Devices[step.Device].App.EditVariable(ctx, app.Env("dev"), "", "K", value)
			if te := w.Tape.Observe("operation", []any{"env-access-write", []any{n, step.Device}}, ErrorCode(werr)); te != nil {
				return te
			}
			switch {
			case m.writes(step.Device) && werr != nil:
				return &Violation{Kind: "env-access/write-refused", Detail: fmt.Errorf("step %d: device %d may write dev: %w", n, step.Device, werr)}
			case !m.writes(step.Device) && werr == nil:
				return &Violation{Kind: "env-access/write-allowed", Detail: fmt.Errorf("step %d: device %d wrote dev against the policy", n, step.Device)}
			case !m.writes(step.Device):
				// Refused by the policy, not by anything else: a reader is
				// denied, and to anyone else dev does not exist.
				want := apperr.CodeAccessDenied
				if !m.reads(step.Device) {
					want = apperr.CodeEnvironmentMissing
				}
				if e := requireCode(werr, want); e != nil {
					return &Violation{Kind: "env-access/write-error", Detail: fmt.Errorf("step %d: device %d: %w", n, step.Device, e)}
				}
			case werr == nil:
				w.Model["dev"]["K"] = value
				m.values = append(m.values, value)
			}
		case "plant":
			// A device that reads dev but may not write it signs a revision
			// with the key it holds and puts it in storage directly. Every
			// reader sets it aside; a writer's revision is just a write.
			if !m.reads(step.Device) {
				break
			}
			value := fmt.Sprintf("planted%d", n+1)
			if err := w.plantRevision(ctx, step.Device, resource, "dev", value); err != nil {
				return err
			}
			if m.writes(step.Device) {
				w.Model["dev"]["K"] = value
				m.values = append(m.values, value)
				lastWriter = step.Device
			}
		default:
			return fmt.Errorf("unknown env access step %q", step.Op)
		}
		if err != nil {
			return err
		}
		if step.Op == "plant" {
			// Checked by every reader below.
		} else if step.Op != "write" {
			// A change of access replaces keys only, except that a head
			// whose author may no longer write is taken over: device 0
			// signs the same content again, so devices that never accepted
			// it keep reading it.
			after, err := w.stateRevisions(ctx, resource)
			if err != nil {
				return err
			}
			// Every revision stays; a key-only change adds none, a takeover
			// exactly one.
			added := 0
			for _, r := range after {
				if !slices.Contains(before, r) {
					added++
				}
			}
			kept := true
			for _, r := range before {
				kept = kept && slices.Contains(after, r)
			}
			takeover := !m.writes(lastWriter)
			if !kept || takeover && added != 1 || !takeover && added != 0 {
				return &Violation{Kind: "env-access/data-rewritten", Detail: fmt.Errorf("step %d %s added %d revisions of dev and kept the others: %v; the head's author may write: %v", n, step.Op, added, kept, !takeover)}
			}
			if takeover {
				lastWriter = 0
			}
		} else if m.writes(step.Device) {
			lastWriter = step.Device
		}
		m.noteReaders(len(w.Devices))
		if err := w.envAccessInvariants(ctx, n, m, resource); err != nil {
			return err
		}
	}
	return nil
}

// checkExposed requires the values device 0 lists as exposed to be exactly
// what the model says the devices that lost access to dev read.
func (w *World) checkExposed(ctx context.Context, n int, m *envAccessModel) error {
	values, err := w.Devices[0].App.ExposedValues(ctx, "dev")
	if err != nil {
		return err
	}
	var got []string
	for _, v := range values {
		if v.File != config.DefaultOutput("dev") || v.Variable != "K" {
			return &Violation{Kind: "env-access/exposed-other", Detail: fmt.Errorf("step %d: %s %s is exposed, dev holds only K", n, v.File, v.Variable)}
		}
		for _, d := range v.Devices {
			got = append(got, d.DeviceID)
		}
	}
	slices.Sort(got)
	var want []string
	for _, i := range m.exposedTo(len(w.Devices)) {
		want = append(want, w.Devices[i].ID)
	}
	slices.Sort(want)
	if te := w.Tape.Observe("operation", []any{"env-access-exposed", n}, got); te != nil {
		return te
	}
	if !slices.Equal(got, want) {
		return &Violation{Kind: "env-access/exposed", Detail: fmt.Errorf("step %d: K is exposed to %v, the model says %v (values %v, read up to %v)", n, got, want, m.values, m.readUpTo)}
	}
	return nil
}

// stateRevisions lists the revisions of resource storage holds.
func (w *World) stateRevisions(ctx context.Context, resource string) ([]digest.Digest, error) {
	cfg, err := config.LoadProjectFrom(w.Devices[0].App.RepositoryDir)
	if err != nil {
		return nil, err
	}
	revs, err := w.Devices[0].Store.Discover(ctx, storage.KindState, storage.StateScope(cfg.WorkspaceID, resource))
	if err != nil {
		return nil, err
	}
	slices.Sort(revs)
	return revs, nil
}

func (w *World) envAccessInvariants(ctx context.Context, n int, m *envAccessModel, resource string) error {
	// The policy engine agrees with the model.
	readers, _, err := w.readersOf(ctx, "dev")
	if err != nil {
		return err
	}
	var want []string
	for i, d := range w.Devices {
		if m.reads(i) {
			want = append(want, d.ID)
		}
	}
	slices.Sort(want)
	if !slices.Equal(readers, want) {
		return &Violation{Kind: "env-access/policy", Detail: fmt.Errorf("step %d: the policy lets %v read dev, the model %v", n, readers, want)}
	}
	if err := w.checkExposed(ctx, n, m); err != nil {
		return err
	}
	// Each device reads exactly what the model allows.
	for i, d := range w.Devices {
		got, err := d.App.ListVariables(ctx, "dev", "")
		if te := w.Tape.Observe("operation", []any{"env-access-read", []any{n, i}}, []any{got, ErrorCode(err)}); te != nil {
			return te
		}
		if !m.reads(i) {
			if len(got) != 0 || requireCode(err, apperr.CodeEnvironmentMissing) != nil && requireCode(err, apperr.CodeAccessDenied) != nil {
				return &Violation{Kind: "env-access/read-allowed", Detail: fmt.Errorf("step %d: device %d read dev against the policy: %v %v", n, i, got, err)}
			}
			// Not even its name: only that there is one.
			catalog, err := d.App.EnvironmentCatalog(ctx)
			if err != nil {
				return err
			}
			if te := w.Tape.Observe("operation", []any{"env-access-hidden", []any{n, i}}, catalog.Hidden); te != nil {
				return te
			}
			if catalog.Hidden != 1 {
				return &Violation{Kind: "env-access/hidden-count", Detail: fmt.Errorf("step %d: device %d counts %d hidden environments, want 1", n, i, catalog.Hidden)}
			}
			for _, e := range catalog.Environments {
				if te := w.Tape.Observe("operation", []any{"env-access-list", []any{n, i}}, e.Name); te != nil {
					return te
				}
				if e.Name == "dev" || e.Incarnation == strings.TrimPrefix(resource, config.ResourcePrefix) {
					return &Violation{Kind: "env-access/name-shown", Detail: fmt.Errorf("step %d: device %d lists dev, which it may not read", n, i)}
				}
			}
			continue
		}
		if err != nil {
			return &Violation{Kind: "env-access/read-refused/" + ErrorCode(err), Detail: fmt.Errorf("step %d: device %d: %w", n, i, err)}
		}
		if !maps.Equal(got, w.Model["dev"]) {
			return &Violation{Kind: "model/dev", Detail: fmt.Errorf("step %d: device %d reads %v, want %v", n, i, got, w.Model["dev"])}
		}
	}
	// The newest key opens for exactly the readers.
	cfg, err := config.LoadProjectFrom(w.Devices[0].App.RepositoryDir)
	if err != nil {
		return err
	}
	store := w.Devices[0].Store
	view, err := wsp.LoadControl(ctx, store, cfg.WorkspaceID, digest.Digest(cfg.ControlGenesis), nil)
	if err != nil {
		return err
	}
	bundles, err := wsp.LoadKeys(ctx, store, view, cfg.WorkspaceID, resource)
	if err != nil {
		return err
	}
	heads := wsp.KeyHeads(bundles)
	if len(heads) != 1 {
		return &Violation{Kind: "env-access/key-heads", Detail: fmt.Errorf("step %d: dev has %d key heads", n, len(heads))}
	}
	for i, d := range w.Devices {
		id, err := d.Keys.Load(ctx, cfg.WorkspaceID)
		if err != nil {
			return err
		}
		keys, err := reachableKeysIn(ctx, store, bundles, id.Identity)
		_ = id.Close()
		if err != nil {
			return err
		}
		_, opens := keys[heads[0].Digest]
		if opens != m.reads(i) {
			return &Violation{Kind: "env-access/key", Detail: fmt.Errorf("step %d: the newest key of dev opens for device %d: %v, it may read: %v", n, i, opens, m.reads(i))}
		}
	}
	return nil
}

// plantRevision signs, as device actor, a revision of resource on its current
// heads that sets K to value, sealed with the newest key, which actor must
// open, and publishes it without the app.
func (w *World) plantRevision(ctx context.Context, actor int, resource, name, value string) error {
	d := w.Devices[actor]
	cfg, err := config.LoadProjectFrom(d.App.RepositoryDir)
	if err != nil {
		return err
	}
	view, err := wsp.LoadControl(ctx, d.Store, cfg.WorkspaceID, digest.Digest(cfg.ControlGenesis), nil)
	if err != nil {
		return err
	}
	control, err := view.Head()
	if err != nil {
		return err
	}
	bundles, err := wsp.LoadKeys(ctx, d.Store, view, cfg.WorkspaceID, resource)
	if err != nil {
		return err
	}
	heads := wsp.KeyHeads(bundles)
	if len(heads) != 1 {
		return fmt.Errorf("planting into %s with %d key heads", resource, len(heads))
	}
	id, err := d.Keys.Load(ctx, cfg.WorkspaceID)
	if err != nil {
		return err
	}
	keys, err := reachableKeysIn(ctx, d.Store, bundles, id.Identity)
	_ = id.Close()
	if err != nil {
		return err
	}
	key, ok := keys[heads[0].Digest]
	if !ok {
		return fmt.Errorf("device %d cannot open the newest key of %s", actor, resource)
	}
	states, err := wsp.LoadStates(ctx, d.Store, view, cfg.WorkspaceID, resource)
	if err != nil {
		return err
	}
	var parents []digest.Digest
	for _, h := range states.Heads {
		parents = append(parents, h.Digest)
	}
	slices.Sort(parents)
	vars := maps.Clone(w.Model[name])
	vars["K"] = value
	data, err := dotenv.Format(vars)
	if err != nil {
		return err
	}
	content := map[string]string{"enbu:name": name, app.FileKeyPrefix + config.DefaultOutput(name): base64.StdEncoding.EncodeToString(data)}
	plaintext, err := json.Marshal(content)
	if err != nil {
		return err
	}
	nonce, err := d.App.Runtime.Random(wsp.NonceSize)
	if err != nil {
		return err
	}
	cipher, err := wsp.Seal(key, plaintext, wsp.StateAD(heads[0].Digest), nonce)
	if err != nil {
		return err
	}
	signer, err := d.Keys.Signer(cfg.WorkspaceID)
	if err != nil {
		return err
	}
	defer func() { _ = signer.Close() }()
	state := wsp.State{Workspace: cfg.WorkspaceID, Resource: resource, Control: control.Digest, Parents: parents, Author: signer.Public().DeviceID(), Ciphertext: digest.FromBytes(cipher), Keys: heads[0].Digest, CreatedAt: d.App.Runtime.Clock.Now().Unix()}
	signed, err := wsp.SignState(state, signer)
	if err != nil {
		return err
	}
	obj := storage.Object{Kind: storage.KindState, Scope: state.Scope(), Rev: digest.FromBytes(signed), Head: signed, Payload: cipher}
	if err := d.Store.Publish(ctx, obj); err != nil {
		return err
	}
	return w.Tape.Observe("plant", []any{actor, resource, value}, obj.Rev)
}
