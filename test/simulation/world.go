package simulation

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	mathrand "math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/enbu-net/enbu/pkg/wsp"
)

type Device struct {
	App   *app.App
	Store *Store
	Keys  *Keys
	ID    string
}
type World struct {
	Tape      *Tape
	Scheduler *Scheduler
	Devices   []*Device
	Root      string
	Model     map[string]map[string]string
	Clock     string
	timeline  *clock.Fake
	tick      uint64
	// ids counts the IDs each device made: devices run at once, so one
	// counter for all would hand out IDs in scheduling order.
	ids *deviceIDs
	// locations holds each storage URL's objects; routes, once storage moves
	// are enabled (RouteStorage), each device's view of a URL other than
	// simulationStorage.
	locations map[string]storage.Store
	routes    map[int]map[string]*Store
	routed    bool
	// writes counts the boundaries that may have changed storage, so
	// readerMemo can tell when its answers are stale.
	writes     uint64
	readerMemo map[string]readerAnswer
	// The oracle's own Control views, its decisions per Control and
	// resource, and the resources environments name as of namedAt writes.
	oracleControls *wsp.ControlMemo
	decided        map[[2]string][]string
	named          map[string]string
	namedAt        uint64
	namedNext      int
	// headOrder picks the order a serial head fetch takes, from the seed.
	headOrder *seededOrder
}

// deviceIDs counts the IDs each device made.
type deviceIDs struct {
	mu sync.Mutex
	n  map[int]uint64
}

func (d *deviceIDs) next(device int) uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.n[device]++
	return d.n[device]
}

type seededOrder struct {
	mu  sync.Mutex
	rng *mathrand.Rand
}

// serialReads makes ctx fetch heads one at a time, in an order the seed
// picks: the real fetch runs a batch in parallel, so heads come back, and a
// terminal failure stops the batch, in any order.
func (w *World) serialReads(ctx context.Context) context.Context {
	return wsp.WithHeadOrder(ctx, func(n int) []int {
		if n < 2 {
			return []int{0}[:n]
		}
		w.headOrder.mu.Lock()
		defer w.headOrder.mu.Unlock()
		return w.headOrder.rng.Perm(n)
	})
}

// advance moves time on at every storage boundary and counts the writes.
func (w *World) advance(method string) {
	w.tick++
	w.timeline.Advance(time.Millisecond)
	switch method {
	case "head", "blob", "discover", "scopes":
	default:
		w.writes++
	}
}

func NewWorld(root string, tape *Tape, n int) (*World, error) {
	w := &World{timeline: clock.NewFakeAt(time.Unix(1700000000, 0)), Tape: tape, Scheduler: NewScheduler(tape), ids: &deviceIDs{n: map[int]uint64{}}, headOrder: &seededOrder{rng: mathrand.New(mathrand.NewPCG(tape.Recording.Seed, 0x48454144))}, Root: root, Model: map[string]map[string]string{"default": {}}}
	memory := storagetest.NewMemory()
	w.locations = map[string]storage.Store{simulationStorage: memory}
	for i := range n {
		dir := filepath.Join(root, fmt.Sprintf("device-%d", i))
		if e := os.MkdirAll(dir, 0700); e != nil {
			return nil, e
		}
		k := &Keys{Tape: tape, Device: i}
		s := &Store{Store: memory, Tape: tape, Device: i, advance: w.advance}
		a := w.newApp(i, n, k, s)
		w.Devices = append(w.Devices, &Device{App: a, Store: s, Keys: k})
	}
	return w, nil
}
func ErrorCode(e error) string {
	if e == nil {
		return ""
	}
	if errors.Is(e, ErrCrash) {
		return "crash"
	}
	if a, ok := errors.AsType[*apperr.Error](e); ok {
		return string(a.Code())
	}
	if errors.Is(e, context.Canceled) {
		return "canceled"
	}
	// Record the wrapping chain of types (never messages, which may contain
	// temporary paths), so different unclassified failures stay distinct.
	types := []string{}
	for cause := e; cause != nil && len(types) < 8; cause = errors.Unwrap(cause) {
		types = append(types, fmt.Sprintf("%T", cause))
	}
	return strings.Join(types, "<")
}
func (w *World) Observe(name string, input, output any, e error) error {
	if te := w.Tape.Observe("operation", []any{name, input}, []any{output, ErrorCode(e)}); te != nil {
		return fmt.Errorf("observing %s (operation error: %v): %w", name, e, te)
	}
	return e
}
func (w *World) Share(from int) error {
	c, e := config.LoadProjectFrom(w.Devices[from].App.RepositoryDir)
	if e != nil {
		return e
	}
	for i, d := range w.Devices {
		if i != from {
			if e := config.SaveProjectTo(d.App.RepositoryDir, c); e != nil {
				return e
			}
		}
	}
	return w.Tape.Observe("share-config", from, c)
}

// ShareByInvite hands the founder's workspace to every other device the way a
// person without Git does: the admin's invite code, pasted on each device.
func (w *World) ShareByInvite(ctx context.Context, from int) error {
	code, e := w.Devices[from].App.InviteCode()
	if e != nil {
		return e
	}
	for i, d := range w.Devices {
		if i != from {
			if e := d.App.AcceptInvite(ctx, code); e != nil {
				return e
			}
		}
	}
	return w.Tape.Observe("share-invite", from, code)
}

func (w *World) Bootstrap(ctx context.Context) error {
	ctx = w.serialReads(ctx)
	for i, d := range w.Devices {
		if i > 0 {
			if e := w.Share(0); e != nil {
				return e
			}
		}
		r, e := d.App.InitializeRepository(ctx, app.InitOptions{})
		if e := w.Observe("init", i, r, e); e != nil {
			return e
		}
		if !r.KeyCreated {
			return fmt.Errorf("new device was not reported as newly created")
		}
		d.ID = r.DeviceID
		if i > 0 {
			if !r.Pending {
				return fmt.Errorf("unapproved device did not remain pending")
			}
			if _, err := d.App.ListVariables(ctx, "default", ""); requireCode(err, apperr.CodeNotMember) != nil {
				return fmt.Errorf("pending device could read: %v", err)
			}
			if err := requireCode(d.App.AddVariable(ctx, app.Env("default"), "", "UNAPPROVED", "x"), apperr.CodeNotMember); err != nil {
				return err
			}
			e := w.Devices[0].App.ApproveMember(ctx, d.ID, "")
			if e := w.Observe("approve", i, nil, e); e != nil {
				return e
			}
		}
	}
	return nil
}
func (w *World) Check(ctx context.Context, env string) error {
	all := make([]int, len(w.Devices))
	for i := range all {
		all[i] = i
	}
	return w.CheckDevices(ctx, env, all)
}

// CheckDevices is Check of the listed devices only.
func (w *World) CheckDevices(ctx context.Context, env string, devices []int) error {
	return w.CheckEnvironments(ctx, []string{env}, devices)
}

// CheckEnvironments checks every env on each listed device, reading them all
// in one ListVariablesOf call per device.
func (w *World) CheckEnvironments(ctx context.Context, envs []string, devices []int) error {
	ctx = w.serialReads(ctx)
	mayRead := make([]func(int) bool, len(envs))
	for j, env := range envs {
		var err error
		if mayRead[j], err = w.readers(ctx, env); err != nil {
			return err
		}
	}
	for _, i := range devices {
		results, err := w.Devices[i].App.ListVariablesOf(ctx, envs)
		for j, env := range envs {
			got, e := map[string]string(nil), err
			if err == nil {
				got, e = results[j].Variables, results[j].Err
			}
			if v := w.checkRead(i, env, mayRead[j](i), got, e); v != nil {
				return v
			}
		}
	}
	return nil
}

// checkRead checks what device i read of env against the model.
func (w *World) checkRead(i int, env string, mayRead bool, got map[string]string, e error) error {
	want := w.Model[env]
	if !mayRead {
		// The policy keeps this device out: it reads nothing, and the
		// environment does not exist to it.
		if te := w.Tape.Observe("operation", []any{"check-denied", []any{i, env}}, []any{got, ErrorCode(e)}); te != nil {
			return te
		}
		if len(got) != 0 || requireCode(e, apperr.CodeEnvironmentMissing) != nil && requireCode(e, apperr.CodeAccessDenied) != nil {
			return &Violation{Kind: "check/denied/" + env, Detail: fmt.Errorf("device %d read what the policy denies: %v %v", i, got, e)}
		}
		return nil
	}
	if e != nil && len(want) == 0 && app.IsNotFoundError(e) {
		e = nil
		got = map[string]string{}
	}
	if te := w.Tape.Observe("operation", []any{"check", []any{i, env, want}}, []any{got, ErrorCode(e)}); te != nil {
		return fmt.Errorf("observing check (operation error: %v): %w", e, te)
	}
	if e != nil {
		// A member failing to read the modeled state is an oracle failure, so
		// it must be shrinkable like any other violation.
		return &Violation{Kind: "check/read/" + env + "/" + ErrorCode(e), Detail: fmt.Errorf("device %d: %w", i, e)}
	}
	if !reflect.DeepEqual(got, want) {
		return &Violation{Kind: mismatchKind(env, got, want), Detail: fmt.Errorf("reference mismatch device %d env %s: got %v want %v", i, env, got, want)}
	}
	return nil
}

// mismatchKind names a model mismatch by env and the first key that differs.
func mismatchKind(env string, got, want map[string]string) string {
	all := map[string]bool{}
	for key := range want {
		all[key] = true
	}
	for key := range got {
		all[key] = true
	}
	ordered := make([]string, 0, len(all))
	for key := range all {
		ordered = append(ordered, key)
	}
	sort.Strings(ordered)
	for _, key := range ordered {
		gv, gok := got[key]
		wv, wok := want[key]
		if gok != wok || gv != wv {
			return "model/" + env + "/" + key
		}
	}
	return "model/" + env
}

func (w *World) runBatch(ctx context.Context, hold string, ops []func(int) error) ([]error, error) {
	devices := make([]int, len(ops))
	for i := range devices {
		devices[i] = i
	}
	return w.runDeviceBatch(ctx, hold, devices, ops)
}

func (w *World) runDeviceBatch(ctx context.Context, hold string, devices []int, ops []func(int) error) ([]error, error) {
	if len(devices) != len(ops) {
		return nil, fmt.Errorf("device and operation counts differ")
	}
	seen := map[int]bool{}
	for _, i := range devices {
		if i < 0 || i >= len(w.Devices) || seen[i] {
			return nil, fmt.Errorf("invalid or duplicate batch device %d", i)
		}
		seen[i] = true
	}
	jobs := make([]func(*Actor) error, len(ops))
	for i, op := range ops {
		jobs[i] = func(actor *Actor) error {
			device := devices[i]
			w.Devices[device].Store.Actor = actor
			defer func() { w.Devices[device].Store.Actor = nil }()
			return op(device)
		}
	}
	w.Scheduler.Hold = hold
	results, e := w.Scheduler.Run(ctx, jobs)
	if e != nil {
		return nil, e
	}
	for i, e := range results {
		if te := w.Tape.Observe("batch-result", i, ErrorCode(e)); te != nil {
			return nil, te
		}
	}
	return results, nil
}
func (w *World) Batch(ctx context.Context, hold string, ops []func(int) error) error {
	results, e := w.runBatch(ctx, hold, ops)
	if e != nil {
		return e
	}
	for i, e := range results {
		if e != nil {
			return fmt.Errorf("actor %d: %w", i, e)
		}
	}
	return nil
}
func clone(m map[string]string) map[string]string {
	out := map[string]string{}
	maps.Copy(out, m)
	return out
}

// Restart discards process-owned App, Runtime and identity-manager wrappers.
// Storage faults belong to the external harness; only synthetic key material
// and files represent durable device state.
func (w *World) Restart(i int) {
	d := w.Devices[i]
	d.Keys = &Keys{Tape: w.Tape, Device: i, workspaces: d.Keys.workspaces}
	d.App = w.newApp(i, len(w.Devices), d.Keys, d.Store)
}

func (w *World) newApp(i, n int, k *Keys, s *Store) *app.App {
	dir := filepath.Join(w.Root, fmt.Sprintf("device-%d", i))
	a := &app.App{Storage: s, Identities: k, RepositoryDir: dir, DataDir: filepath.Join(dir, "data"), RepoDetector: simulationRepo, TokenProvider: simulationToken, Memory: app.NewMemory().KeepKeys()}
	a.Runtime = app.Runtime{StorageURL: simulationStorage, Clock: deviceClock{Fake: w.timeline, world: w, device: i, devices: n}, NewID: func() string {
		return fmt.Sprintf("%08x-0000-4000-8%03x-%012x", uint32(w.Tape.Recording.Seed), i, w.ids.next(i))
	}, Encrypt: func(p []byte, r []string) ([]byte, error) {
		var b []byte
		e := w.Tape.Value("encrypt", []any{i, p, r}, func() (any, error) { return age.EncryptForPublicKeys(p, r) }, &b)
		return b, e
	}, Random: func(n int) ([]byte, error) {
		var b []byte
		e := w.Tape.Value("random", []any{i, n}, func() (any, error) {
			out := make([]byte, n)
			_, err := rand.Read(out)
			return out, err
		}, &b)
		return b, e
	}}
	if w.routed {
		w.route(i, a)
	}
	return a
}

func simulationRepo(context.Context, string) (string, string, error) {
	return "team", "workspace", nil
}

func simulationToken() (string, string, error) {
	return "synthetic-token", "simulation", nil
}
