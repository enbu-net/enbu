package simulation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func (w *World) scenarioWriteFaults(ctx context.Context, a, b *app.App) error {
	for _, mode := range []string{"before", "after", "cancel"} {
		key := "FAULT_" + mode
		w.Devices[0].Store.Arm(Fault{Method: "publish", At: 1, Mode: mode})
		e := a.AddVariable(ctx, app.Env("default"), "", key, "durable")
		if e == nil {
			return fmt.Errorf("%s publish failure not delivered", mode)
		}
		w.Devices[0].Store.Arm(Fault{})
		if mode == "after" {
			w.Model["default"][key] = "durable"
		}
		if e := w.Check(ctx, "default"); e != nil {
			return e
		}
		if mode != "after" {
			if e := a.AddVariable(ctx, app.Env("default"), "", key, "durable"); e != nil {
				return e
			}
			w.Model["default"][key] = "durable"
		}
	}
	return w.Check(ctx, "default")
}

func (w *World) scenarioReadFaults(ctx context.Context, a, b *app.App) error {
	for _, f := range []Fault{{Method: "head", At: 1, Mode: "before"}, {Method: "head", At: 1, Mode: "corrupt"}, {Method: "head", At: 1, Mode: "missing"}, {Method: "blob", At: 1, Mode: "short"}, {Method: "blob", At: 1, Mode: "corrupt"}, {Method: "blob", At: 1, Mode: "missing"}, {Method: "discover", At: 1, Mode: "before"}, {Method: "discover", At: 1, Mode: "stale"}} {
		if e := os.RemoveAll(a.CacheDir()); e != nil {
			return e
		}
		w.Devices[0].Store.Arm(f)
		got, e := a.ListVariables(ctx, "default", "")
		if e == nil && !reflect.DeepEqual(got, w.Model["default"]) {
			return fmt.Errorf("read fault exposed incorrect state: %+v", f)
		}
		if w.Devices[0].Store.calls[f.Method] < f.At {
			return fmt.Errorf("fault not reached: %+v", f)
		}
		w.Devices[0].Store.Arm(Fault{})
		w.Restart(0)
		a = w.Devices[0].App
		if e := w.Check(ctx, "default"); e != nil {
			return e
		}
	}
	return nil
}

func (w *World) scenarioLocalCorruption(ctx context.Context, a, b *app.App) error {
	// Personal state corruption must not silently select the team default.
	id, e := a.WorkspaceID()
	if e != nil {
		return e
	}
	if e := config.SaveLocalStateTo(a.LocalStateDir(), id, &config.LocalConfig{}); e != nil {
		return e
	}
	files, e := filepath.Glob(filepath.Join(a.LocalStateDir(), "state", "*.toml"))
	if e != nil || len(files) != 1 {
		return fmt.Errorf("state file missing: %v", e)
	}
	data, e := os.ReadFile(files[0])
	if e != nil {
		return e
	}
	if e := os.WriteFile(files[0], []byte("[malformed"), 0600); e != nil {
		return e
	}
	if _, e := a.CurrentEnvironment(ctx); e == nil {
		return fmt.Errorf("corrupt personal state silently accepted")
	}
	if e := os.WriteFile(files[0], data, 0600); e != nil {
		return e
	}
	// A corrupt optimization cache must be discarded and rebuilt.
	damaged := 0
	if e := filepath.WalkDir(a.CacheDir(), func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		damaged++
		return os.WriteFile(path, []byte("damaged"), 0600)
	}); e != nil {
		return e
	}
	if damaged == 0 {
		return fmt.Errorf("no cache file to damage in %s", a.CacheDir())
	}
	w.Restart(0)
	return w.Check(ctx, "default")
}

func (w *World) scenarioAdversarialStorage(ctx context.Context, a, b *app.App) error {
	c, e := config.LoadProjectFrom(a.RepositoryDir)
	if e != nil {
		return e
	}
	scope := storage.StateScope(c.WorkspaceID, c.Resource("default"))
	// Digest-valid objects with invalid signatures or encoding carry no authority.
	for _, kind := range []storage.Kind{storage.KindState, storage.KindControl, storage.KindRequest} {
		var sc string
		switch kind {
		case storage.KindState:
			sc = scope
		case storage.KindRequest:
			sc = storage.RequestScope(0)
		default:
		}
		o := storagetest.Object(kind, sc, "forged signed object", "forged ciphertext")
		if e := w.Devices[0].Store.Publish(ctx, o); e != nil {
			return e
		}
	}
	if e := w.Check(ctx, "default"); e != nil {
		return e
	}
	requests, e := a.ListJoinRequests(ctx)
	if e != nil {
		return e
	}
	if len(requests) != 0 {
		return fmt.Errorf("forged request gained authority")
	}
	// Removing an acknowledged current state must fail closed on every device.
	revs, e := w.Devices[0].Store.Discover(ctx, storage.KindState, scope)
	if e != nil {
		return e
	}
	var saved []storage.Object
	for _, rev := range revs {
		head, e := w.Devices[0].Store.FetchHead(ctx, storage.KindState, scope, rev)
		if e != nil {
			return e
		}
		blob, e := storage.ReadPayload(ctx, w.Devices[0].Store, storage.KindState, scope, rev, storage.MaxPayloadBytes)
		if e != nil {
			return e
		}
		saved = append(saved, storage.Object{Kind: storage.KindState, Scope: scope, Rev: rev, Head: head, Payload: blob})
		if e := w.Devices[0].Store.Delete(ctx, storage.KindState, scope, rev); e != nil {
			return e
		}
	}
	for _, d := range w.Devices {
		if _, e := d.App.ListVariables(ctx, "default", ""); requireCode(e, apperr.CodeRollback) != nil {
			return fmt.Errorf("rollback accepted: %v", e)
		}
	}
	for _, o := range saved {
		if e := w.Devices[0].Store.Publish(ctx, o); e != nil {
			return e
		}
	}
	return w.Check(ctx, "default")
}

func (w *World) scenarioDeleteFaults(ctx context.Context, a, b *app.App) error {
	for _, mode := range []string{"before", "after"} {
		if e := a.EditVariable(ctx, app.Env("default"), "", "BASE", mode); e != nil {
			return e
		}
		w.Model["default"]["BASE"] = mode
		// A compaction deletes what the one before it listed.
		if _, e := a.CompactHistory(ctx, "default", 1); e != nil {
			return e
		}
		if e := a.EditVariable(ctx, app.Env("default"), "", "BASE", mode+"-again"); e != nil {
			return e
		}
		w.Model["default"]["BASE"] = mode + "-again"
		w.Devices[0].Store.Arm(Fault{Method: "delete", At: 1, Mode: mode})
		if _, e := a.CompactHistory(ctx, "default", 1); e == nil {
			return fmt.Errorf("delete failure not delivered")
		}
		w.Devices[0].Store.Arm(Fault{})
		if e := w.Check(ctx, "default"); e != nil {
			return e
		}
		if _, e := a.CompactHistory(ctx, "default", 1); e != nil {
			return e
		}
	}
	return w.Check(ctx, "default")
}

func (w *World) scenarioPartitionRecovery(ctx context.Context, a, b *app.App) error {
	w.Devices[1].Store.Arm(Fault{Method: "*", At: 0, Mode: "partition"})
	if e := b.AddVariable(ctx, app.Env("default"), "", "OFFLINE", "lost"); e == nil {
		return fmt.Errorf("partitioned write acknowledged")
	}
	if e := a.AddVariable(ctx, app.Env("default"), "", "ONLINE", "kept"); e != nil {
		return e
	}
	w.Model["default"]["ONLINE"] = "kept"
	w.Devices[1].Store.Arm(Fault{})
	w.Restart(1)
	if e := app.SyncEnvironment(ctx, w.Devices[1].App, "default"); e != nil {
		return e
	}
	return w.Check(ctx, "default")
}

func (w *World) scenarioStaleWriter(ctx context.Context, a, b *app.App) error {
	if e := w.Check(ctx, "default"); e != nil {
		return e
	}
	if e := a.AddVariable(ctx, app.Env("default"), "", "FROM_A", "kept"); e != nil {
		return e
	}
	w.Model["default"]["FROM_A"] = "kept"
	w.Devices[1].Store.Arm(Fault{Method: "discover", At: 0, Mode: "stale"})
	if e := b.AddVariable(ctx, app.Env("default"), "", "FROM_B", "kept"); e != nil {
		return e
	}
	w.Model["default"]["FROM_B"] = "kept"
	w.Devices[1].Store.Arm(Fault{})
	if e := app.SyncEnvironment(ctx, a, "default"); e != nil {
		return e
	}
	return w.Check(ctx, "default")
}

func (w *World) scenarioConcurrentEnvironments(ctx context.Context, a, b *app.App) error {
	if e := a.CreateEnvironment(ctx, "alpha"); e != nil {
		return e
	}
	if e := b.CreateEnvironment(ctx, "beta"); e != nil {
		return e
	}
	if e := a.AddVariable(ctx, app.Env("alpha"), "", "ALPHA", "a"); e != nil {
		return e
	}
	if e := b.AddVariable(ctx, app.Env("beta"), "", "BETA", "b"); e != nil {
		return e
	}
	// A member update must include environments another member created.
	if e := a.RemoveMember(ctx, w.Devices[1].ID); e != nil {
		return e
	}
	if _, e := b.InitializeRepository(ctx, app.InitOptions{}); e != nil {
		return e
	}
	if e := a.ApproveMember(ctx, w.Devices[1].ID, ""); e != nil {
		return e
	}
	snapshot, e := a.ReadWorkspace(ctx)
	if e != nil {
		return e
	}
	if snapshot.Environment != "alpha" || snapshot.FileVariables(snapshot.Output)["ALPHA"] != "a" || len(snapshot.Environments) != 3 {
		return fmt.Errorf("workspace snapshot mixed the active environment and its secrets")
	}
	w.Model["alpha"] = map[string]string{"ALPHA": "a"}
	w.Model["beta"] = map[string]string{"BETA": "b"}
	if e := w.Check(ctx, "alpha"); e != nil {
		return e
	}
	if e := w.Check(ctx, "beta"); e != nil {
		return e
	}
	return w.Check(ctx, "default")
}

func (w *World) scenarioConcurrentFaults(ctx context.Context, a, b *app.App) error {
	for index, mode := range []string{"before", "after", "crash-before", "crash-after"} {
		left, right := fmt.Sprintf("LEFT_%d", index), fmt.Sprintf("RIGHT_%d", index)
		w.Devices[0].Store.Arm(Fault{Method: "publish", At: 1, Mode: mode})
		results, e := w.runBatch(ctx, "publish", []func(int) error{func(int) error { return a.AddVariable(ctx, app.Env("default"), "", left, "a") }, func(int) error { return b.AddVariable(ctx, app.Env("default"), "", right, "b") }})
		if e != nil {
			return e
		}
		if results[0] == nil || results[1] != nil {
			return fmt.Errorf("concurrent fault %s: %v", mode, results)
		}
		w.Devices[0].Store.Arm(Fault{})
		if errors.Is(results[0], ErrCrash) {
			w.Restart(0)
			a = w.Devices[0].App
		}
		w.Model["default"][right] = "b"
		if mode == "after" || mode == "crash-after" {
			w.Model["default"][left] = "a"
		}
		if e := w.Check(ctx, "default"); e != nil {
			return e
		}
		if _, ok := w.Model["default"][left]; !ok {
			if e := a.AddVariable(ctx, app.Env("default"), "", left, "a"); e != nil {
				return e
			}
			w.Model["default"][left] = "a"
		}
		if e := app.SyncEnvironment(ctx, a, "default"); e != nil {
			return e
		}
		if e := w.Check(ctx, "default"); e != nil {
			return e
		}
	}
	return nil
}
