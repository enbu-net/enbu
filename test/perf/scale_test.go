package perf

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/enbu-net/enbu/pkg/wsp"
)

func TestMain(m *testing.M) { os.Exit(apptest.IsolateDataDir(m)) }

// Knobs, from the environment so CI picks the size without code changes.
//
//	ENBU_PERF_MEMBERS  devices in the workspace (default 6; CI: 100 per pull request, 1000 nightly)
//	ENBU_PERF_ENVS     environments, default included (default 4)
//	ENBU_PERF_BUDGET   the longest any one operation may take (default 2m)
//	ENBU_PERF_REPORT   a file to append the Markdown report to (CI: $GITHUB_STEP_SUMMARY)
func knob(t *testing.T, name string, def int) int {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		t.Fatalf("%s=%q is not a positive number", name, v)
	}
	return n
}

type repoDetector struct{}

func (repoDetector) LoadRepo(context.Context, string) (string, string, error) {
	return "team", "workspace", nil
}

type tokenProvider struct{}

func (tokenProvider) LoadToken() (string, string, error) { return "synthetic-token", "perf", nil }

// device is one machine: its own keys, checkpoints, cache and local state,
// sharing only storage and enbu.toml with the others.
type device struct {
	app *app.App
	id  string
	dir string
	ids *apptest.Identities
}

type world struct {
	t       *testing.T
	ctx     context.Context
	root    string
	store   *meter
	devices []*device
	report  report
	budget  time.Duration
	// countRequests says the workspace has the shape the request budgets
	// are set for.
	countRequests bool
	// footprint is what storage held at the end, for the report.
	footprint map[storage.Kind]*sizes
}

func (w *world) newDevice(i int) *device {
	dir := filepath.Join(w.root, fmt.Sprintf("device-%d", i))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		w.t.Fatal(err)
	}
	d := &device{dir: dir, ids: &apptest.Identities{}}
	d.app = w.appFor(d)
	return d
}

// appFor is a new process of d: nothing in memory but what its files keep.
func (w *world) appFor(d *device) *app.App {
	return &app.App{Identities: d.ids, RepositoryDir: d.dir,
		DataDir: filepath.Join(d.dir, "data"), RepoDetector: repoDetector{}, TokenProvider: tokenProvider{}, Memory: app.NewMemory(),
		Runtime: &app.Runtime{StorageURL: "oci://perf.invalid/workspace", OpenStorage: func(string) (storage.Store, error) { return w.store.session(), nil }}}
}

// measure runs op, records how long it took and what it asked of storage,
// and fails the test when it took longer than the budget.
func (w *world) measure(name string, op func() error) {
	w.t.Helper()
	before := w.store.snapshot()
	start := time.Now()
	err := op()
	took := time.Since(start)
	res := result{Name: name, Members: len(w.devices), Took: took, Usage: w.store.snapshot().since(before)}
	w.report.add(res)
	w.t.Logf("%-44s %4d members %10v %6d requests (~%v remote) %9s up %9s down", name, res.Members, took.Round(time.Millisecond), res.Usage.Requests,
		time.Duration(res.Usage.Requests)*requestLatency, human(res.Usage.Up), human(res.Usage.Down))
	if err != nil {
		w.t.Fatalf("%s: %v", name, err)
	}
	if b, over := overBudget(res); over && w.countRequests {
		w.t.Errorf("%s made %d storage requests, more than its budget of %d (test/perf/budget.go)", name, res.Usage.Requests, b)
	}
	if took > w.budget {
		w.t.Errorf("%s took %v, more than the %v budget", name, took.Round(time.Millisecond), w.budget)
	}
}

func human(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1fMiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fKiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%dB", n)
	}
}

func (w *world) admin() *device { return w.devices[0] }

// join makes a new device ask to join and has the admin approve it.
func (w *world) join(i int) *device {
	w.t.Helper()
	d := w.newDevice(i)
	cfg, err := config.LoadProjectFrom(w.admin().dir)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := config.SaveProjectTo(d.dir, cfg); err != nil {
		w.t.Fatal(err)
	}
	r, err := d.app.InitializeRepository(w.ctx, app.InitOptions{Name: fmt.Sprintf("device %d", i)})
	if err != nil {
		w.t.Fatalf("device %d asks to join: %v", i, err)
	}
	d.id = r.DeviceID
	if err := w.admin().app.ApproveMember(w.ctx, d.id, ""); err != nil {
		w.t.Fatalf("approve device %d: %v", i, err)
	}
	w.devices = append(w.devices, d)
	return d
}

func envName(i int) string {
	if i == 0 {
		return "default"
	}
	return fmt.Sprintf("env-%d", i)
}

func secretsOf(env string, n int) map[string]string {
	out := map[string]string{}
	for i := range n {
		out[fmt.Sprintf("KEY_%03d", i)] = fmt.Sprintf("%s-value-%d", env, i)
	}
	return out
}

func (w *world) mustRead(d *device, env string, want map[string]string) {
	w.t.Helper()
	got, err := d.app.ListVariables(w.ctx, env, "")
	if err != nil {
		w.t.Fatalf("read %s: %v", env, err)
	}
	for k, v := range want {
		if got[k] != v {
			w.t.Fatalf("read %s: %s = %q, want %q", env, k, got[k], v)
		}
	}
}

// TestWorkspaceAtScale grows one workspace to ENBU_PERF_MEMBERS devices and
// runs every operation whose cost grows with the team, checking results as
// it goes and failing when any operation exceeds the budget or storage
// objects outgrow their limits.
func TestWorkspaceAtScale(t *testing.T) { //nolint:paralleltest // measures the time of each operation
	members := knob(t, "ENBU_PERF_MEMBERS", defaultMembers)
	envs := knob(t, "ENBU_PERF_ENVS", defaultEnvs)
	budget := 2 * time.Minute
	if v := os.Getenv("ENBU_PERF_BUDGET"); v != "" {
		var err error
		if budget, err = time.ParseDuration(v); err != nil {
			t.Fatalf("ENBU_PERF_BUDGET=%q: %v", v, err)
		}
	}
	if members < 6 {
		t.Fatalf("ENBU_PERF_MEMBERS=%d: the workload needs at least 6 devices", members)
	}
	if members > wsp.MaxPrincipals {
		t.Fatalf("ENBU_PERF_MEMBERS=%d is more than a workspace may hold (%d)", members, wsp.MaxPrincipals)
	}
	w := &world{t: t, ctx: context.Background(), root: t.TempDir(), store: &meter{Store: storagetest.NewMemory()}, budget: budget,
		countRequests: envs == defaultEnvs}
	t.Cleanup(func() {
		if missing := unmeasured(w.report.results); !t.Failed() && len(missing) > 0 {
			t.Errorf("request budgets name operations this run did not measure: %q (test/perf/budget.go)", missing)
		}
	})
	defer w.writeReport(members, envs)

	// Founding, and the environments every member reads.
	founder := w.newDevice(0)
	w.devices = append(w.devices, founder)
	w.measure("found workspace", func() error {
		r, err := founder.app.InitializeRepository(w.ctx, app.InitOptions{Name: "founder"})
		founder.id = r.DeviceID
		return err
	})
	data := map[string]map[string]string{}
	for i := range envs {
		env := envName(i)
		data[env] = secretsOf(env, 20)
		if i > 0 {
			w.measure("create an environment", func() error { return founder.app.CreateEnvironment(w.ctx, env) })
		}
		w.measure("import 20 values into "+env, func() error {
			_, err := founder.app.ImportVariables(w.ctx, app.Env(env), data[env], true)
			return err
		})
	}

	// Devices join one by one, each approved by the admin, which re-keys
	// every environment for the new reader. The last tenth is measured one
	// by one, at nearly the full size.
	tail := max(members-members/10, 2)
	started := time.Now()
	for i := 1; i < members-1; i++ {
		if i%100 == 0 {
			t.Logf("%d devices joined in %v", i, time.Since(started).Round(time.Second))
		}
		if i < tail {
			w.join(i)
			continue
		}
		w.measure("join and approve", func() error { w.join(i); return nil })
	}

	// A device that joins the full workspace in a process that has seen
	// nothing verifies the whole Control history, as a new laptop does.
	app.ClearCaches()
	var newcomer *device
	w.measure("join and approve (new process)", func() error {
		newcomer = w.join(members - 1)
		return nil
	})
	w.measure("first read by the newest device", func() error {
		for env, want := range data {
			w.mustRead(newcomer, env, want)
		}
		return nil
	})
	app.ClearCaches()
	newcomer.app = w.appFor(newcomer)
	w.measure("read in a new process", func() error {
		w.mustRead(newcomer, "default", data["default"])
		return nil
	})

	// Writes: members change values one after another, and each reads what
	// the previous one wrote. A device idle since it joined first fetches
	// every Control and key bundle published since, once; its second write
	// fetches only what changed.
	writers := []*device{w.devices[1], w.devices[members/2], w.devices[members-2]}
	for i, d := range writers {
		key, value := fmt.Sprintf("WRITE_%d", i), fmt.Sprintf("by-writer-%d", i)
		w.measure("write one value (idle since joining)", func() error { return d.app.AddVariable(w.ctx, app.Env("default"), "", key, value) })
		data["default"][key] = value
	}
	for i, d := range writers {
		key, value := fmt.Sprintf("WRITE_AGAIN_%d", i), fmt.Sprintf("by-writer-%d", i)
		w.measure("write one value (up to date)", func() error { return d.app.AddVariable(w.ctx, app.Env("default"), "", key, value) })
		data["default"][key] = value
	}
	w.measure("read after writes", func() error {
		w.mustRead(w.admin(), "default", data["default"])
		return nil
	})

	// Concurrent writes fork the environment; the next read merges the heads.
	concurrent := w.devices[1 : 1+min(8, members-2)]
	w.measure(fmt.Sprintf("%d concurrent writes", len(concurrent)), func() error {
		var wg sync.WaitGroup
		errs := make([]error, len(concurrent))
		for i, d := range concurrent {
			wg.Go(func() {
				// A writer whose environment kept changing while it saved
				// is told so and tries again, as a person would.
				for range 5 {
					errs[i] = d.app.AddVariable(w.ctx, app.Env("default"), "", fmt.Sprintf("CONCURRENT_%d", i), "v")
					if !apperr.Is(errs[i], apperr.CodeConflict) {
						return
					}
				}
			})
		}
		wg.Wait()
		return errors.Join(errs...)
	})
	for i := range concurrent {
		data["default"][fmt.Sprintf("CONCURRENT_%d", i)] = "v"
	}
	w.measure("read merging concurrent heads", func() error {
		w.mustRead(newcomer, "default", data["default"])
		return nil
	})
	w.measure("write joining the heads", func() error { return app.SyncEnvironment(w.ctx, newcomer.app, "default") })

	// Per-environment access: restrict one environment and give a few
	// devices its editor role; each change re-keys it for its readers.
	restricted := envName(1)
	w.measure("restrict an environment", func() error { return w.admin().app.RestrictEnvironment(w.ctx, restricted, true) })
	editors := w.devices[1:4]
	for _, d := range editors {
		w.measure("give an environment role", func() error { return w.admin().app.SetRole(w.ctx, d.id, "editor", restricted, true) })
	}
	outsider := w.devices[4] // not an editor
	w.measure("access checks after restricting", func() error {
		w.mustRead(editors[0], restricted, data[restricted])
		if _, err := outsider.app.ListVariables(w.ctx, restricted, ""); !apperr.Is(err, apperr.CodeEnvironmentMissing) && !apperr.Is(err, apperr.CodeAccessDenied) {
			return fmt.Errorf("a device without the role read %s: %v", restricted, err)
		}
		return nil
	})

	// Removal: each re-keys every environment without the removed device.
	removed := w.devices[members-3 : members-1]
	for _, d := range removed {
		w.measure("remove a member", func() error { return w.admin().app.RemoveMember(w.ctx, d.id) })
	}
	w.measure("write after removals", func() error {
		return w.admin().app.AddVariable(w.ctx, app.Env("default"), "", "AFTER_REMOVAL", "secret")
	})
	data["default"]["AFTER_REMOVAL"] = "secret"
	w.measure("removed devices read nothing new", func() error {
		for _, d := range removed {
			got, err := d.app.ListVariables(w.ctx, "default", "")
			if err == nil && got["AFTER_REMOVAL"] != "" {
				return fmt.Errorf("a removed device read a value written after its removal")
			}
		}
		return nil
	})

	// History: many revisions, then compaction down to the latest.
	for i := range 20 {
		if err := w.admin().app.AddVariable(w.ctx, app.Env("default"), "", fmt.Sprintf("HISTORY_%02d", i), "h"); err != nil {
			t.Fatal(err)
		}
		data["default"][fmt.Sprintf("HISTORY_%02d", i)] = "h"
	}
	w.measure("compact history to 1 revision", func() error {
		_, err := w.admin().app.CompactHistory(w.ctx, "default", 1)
		return err
	})
	w.measure("read after compaction", func() error {
		w.mustRead(newcomer, "default", data["default"])
		return nil
	})

	w.checkFootprint(members)
}

// checkFootprint fails when what storage holds grows faster than the team:
// a Control must stay small whatever the number of members, and a key bundle
// far from the payload limit.
func (w *world) checkFootprint(members int) {
	w.t.Helper()
	fp, err := footprint(w.ctx, w.store.Store)
	if err != nil {
		w.t.Fatal(err)
	}
	for kind, z := range fp {
		w.t.Logf("storage %-10s %6d objects %10s total, largest %s", kind, z.Objects, human(z.Bytes), human(z.Largest))
	}
	if c := fp[storage.KindControl]; c != nil {
		// The genesis holds the policy; every other Control holds a change.
		if c.LargestHd > 64<<10 {
			w.t.Errorf("the largest Control is %s; a Control must not grow with the team", human(c.LargestHd))
		}
		if per := c.Bytes / int64(c.Objects); per > 16<<10 {
			w.t.Errorf("Controls average %s; a Control must not grow with the team", human(per))
		}
	}
	if k := fp[storage.KindKeys]; k != nil && k.Largest > storage.MaxPayloadBytes/2 {
		w.t.Errorf("the largest key bundle is %s for %d members, past half the %s payload limit", human(k.Largest), members, human(storage.MaxPayloadBytes))
	}
	w.footprint = fp
}

func (w *world) writeReport(members, envs int) {
	path := os.Getenv("ENBU_PERF_REPORT")
	if path == "" {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### Workspace at scale: %d members, %d environments\n\n", members, envs)
	b.WriteString("| Operation | Members | Time | Storage requests | Uploaded | Downloaded |\n|---|---:|---:|---:|---:|---:|\n")
	for _, r := range w.report.all() {
		fmt.Fprintf(&b, "| %s | %d | %v | %d | %s | %s |\n", r.Name, r.Members, r.Took.Round(time.Millisecond), r.Usage.Requests, human(r.Usage.Up), human(r.Usage.Down))
	}
	if len(w.footprint) > 0 {
		b.WriteString("\n| Stored kind | Objects | Total | Largest |\n|---|---:|---:|---:|\n")
		for _, kind := range []storage.Kind{storage.KindControl, storage.KindRequest, storage.KindState, storage.KindKeys, storage.KindCompaction, storage.KindPack} {
			if z := w.footprint[kind]; z != nil {
				fmt.Fprintf(&b, "| %s | %d | %s | %s |\n", kind, z.Objects, human(z.Bytes), human(z.Largest))
			}
		}
	}
	b.WriteString("\n")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		w.t.Errorf("report: %v", err)
		return
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(b.String()); err != nil {
		w.t.Errorf("report: %v", err)
	}
}
