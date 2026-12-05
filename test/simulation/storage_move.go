package simulation

import (
	"context"
	"fmt"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

// simulationStorage is the URL every simulated workspace starts in.
const simulationStorage = "oci://simulation.invalid/workspace"

// StorageMoves are admins moving the workspace to other storage while the
// team keeps working (ChangeStorage, followStorage).
var StorageMoves = []string{
	"late-write",
	"chain",
	"two-admins",
	"two-admins-swapped",
	"crash-after-control",
	"lost-control-reply",
	"refound",
}

// RouteStorage lets every device open storage by URL, as a real device does,
// instead of the one store handed in: a device can then follow the Control to
// storage its enbu.toml does not name yet.
func (w *World) RouteStorage() {
	w.routed = true
	for i, d := range w.Devices {
		w.route(i, d.App)
	}
}

func (w *World) route(i int, a *app.App) {
	a.Storage, a.Runtime.StorageURL = nil, ""
	a.Runtime.OpenStorage = func(url string) (storage.Store, error) {
		home := w.Devices[i].Store
		if url == simulationStorage {
			return home, nil
		}
		if w.routes == nil {
			w.routes = map[int]map[string]*Store{}
		}
		if w.routes[i] == nil {
			w.routes[i] = map[string]*Store{}
		}
		if s := w.routes[i][url]; s != nil {
			return s, nil
		}
		location := w.locations[url]
		if location == nil {
			location = storagetest.NewMemory()
			w.locations[url] = location
		}
		s := &Store{Store: location, Tape: w.Tape, Device: i, advance: home.advance, Location: url, home: home}
		w.routes[i][url] = s
		return s, nil
	}
}

// storeIn is device i's view of storage, the one it first used unless it
// followed the workspace to url.
func (w *World) storeIn(i int, url string) storage.Store {
	if moved := w.routes[i][url]; moved != nil {
		return moved
	}
	return w.Devices[i].Store
}

// storageOf is the storage device i's enbu.toml names.
func (w *World) storageOf(i int) (string, error) {
	cfg, err := config.LoadProjectFrom(w.Devices[i].App.RepositoryDir)
	if err != nil {
		return "", err
	}
	return cfg.Storage, nil
}

// followAll runs one read on every device, so each follows any move it has not
// followed yet and brings along what only its old storage holds.
func (w *World) followAll(ctx context.Context) error {
	for i, d := range w.Devices {
		got, e := d.App.ListVariables(ctx, "default", "")
		if te := w.Tape.Observe("operation", []any{"settle", i}, []any{got, ErrorCode(e)}); te != nil {
			return te
		}
	}
	return nil
}

// agreeOnStorage requires every device to end in the storage the admins'
// last move named, reading what the model says.
func (w *World) agreeOnStorage(ctx context.Context, want string) error {
	if err := w.followAll(ctx); err != nil {
		return err
	}
	for i := range w.Devices {
		got, err := w.storageOf(i)
		if err != nil {
			return err
		}
		if got != want {
			return &Violation{Kind: "storage-move/stranded", Detail: fmt.Errorf("device %d stays in %s, want %s", i, got, want)}
		}
	}
	return w.Check(ctx, "default")
}

func (w *World) StorageMove(ctx context.Context, kind string) error {
	ctx = w.serialReads(ctx)
	w.RouteStorage()
	admin := w.Devices[0].App
	const next, last = "oci://simulation.invalid/moved", "oci://simulation.invalid/moved-again"
	switch kind {
	case "late-write":
		return w.lateWriteMove(ctx, next)
	case "chain":
		// Device 2 sleeps through two moves and follows both on waking.
		if err := admin.ChangeStorage(ctx, next); err != nil {
			return err
		}
		if err := w.Devices[1].App.AddVariable(ctx, app.Env("default"), "", "BETWEEN", "moves"); err != nil {
			return err
		}
		w.Model["default"]["BETWEEN"] = "moves"
		if err := admin.ChangeStorage(ctx, last); err != nil {
			return err
		}
		if err := w.Devices[2].App.AddVariable(ctx, app.Env("default"), "", "WOKE", "late"); err != nil {
			return err
		}
		w.Model["default"]["WOKE"] = "late"
		return w.agreeOnStorage(ctx, last)
	case "two-admins":
		return w.twoAdminMoves(ctx, next, last)
	case "two-admins-swapped":
		// The admin whose move a merge does not pick is the one that saves it.
		return w.twoAdminMoves(ctx, last, next)
	case "crash-after-control", "lost-control-reply":
		return w.interruptedMove(ctx, kind, next)
	case "refound":
		return w.refound(ctx, next)
	default:
		return fmt.Errorf("unknown storage move %q", kind)
	}
}

// lateWriteMove races a member's write against the admin's migration. The
// write either lands before the copy, makes the migration stop and retry, or
// lands in the old storage after the Control moved, where whoever follows
// copies it.
func (w *World) lateWriteMove(ctx context.Context, next string) error {
	results, err := w.runDeviceBatch(ctx, "publish", []int{0, 2}, []func(int) error{
		func(int) error { return w.Devices[0].App.ChangeStorage(ctx, next) },
		func(int) error { return w.Devices[2].App.AddVariable(ctx, app.Env("default"), "", "LATE", "written") },
	})
	if err != nil {
		return err
	}
	if results[1] != nil {
		return fmt.Errorf("the write racing the migration failed: %w", results[1])
	}
	w.Model["default"]["LATE"] = "written"
	if results[0] != nil {
		// The source changed under the copy: the admin pauses and retries.
		if e := requireCode(results[0], apperr.CodeInvalidArgument); e != nil {
			return e
		}
		if e := w.Devices[0].App.ChangeStorage(ctx, next); e != nil {
			return e
		}
	}
	return w.agreeOnStorage(ctx, next)
}

// twoAdminMoves has two admins move the workspace to different storage at
// once. Whatever the merge of their Controls names, every device must end up
// there with every write.
func (w *World) twoAdminMoves(ctx context.Context, first, second string) error {
	a := w.Devices[0].App
	if err := a.SetRole(ctx, w.Devices[1].ID, "admin", "", true); err != nil {
		return err
	}
	results, err := w.runDeviceBatch(ctx, "publish", []int{0, 1}, []func(int) error{
		func(int) error { return a.ChangeStorage(ctx, first) },
		func(int) error { return w.Devices[1].App.ChangeStorage(ctx, second) },
	})
	if err != nil {
		return err
	}
	for i, e := range results {
		// An admin who finds the other's move or Control under the lock
		// stops; the other move stands.
		if e != nil && requireCode(e, apperr.CodeConflict) != nil && requireCode(e, apperr.CodeInvalidArgument) != nil && requireCode(e, apperr.CodeControlForked) != nil {
			return fmt.Errorf("admin %d's migration: %w", i, e)
		}
	}
	// The first round joins any fork and carries its resolution to an admin
	// that saved the move it does not pick; the second lets that admin follow.
	for range 2 {
		if err := w.followAll(ctx); err != nil {
			return err
		}
	}
	want, err := w.storageOf(0)
	if err != nil {
		return err
	}
	if err := w.Devices[2].App.AddVariable(ctx, app.Env("default"), "", "AFTER", "moves"); err != nil {
		return err
	}
	w.Model["default"]["AFTER"] = "moves"
	return w.agreeOnStorage(ctx, want)
}

// interruptedMove stops the admin's migration right after its Control lands
// in the old storage, before the Control reaches the new one and enbu.toml
// names it: the device crashes, or the reply is lost. Running the migration
// again, or any operation, must finish the move rather than strand anyone.
func (w *World) interruptedMove(ctx context.Context, kind, next string) error {
	d := w.Devices[0]
	mode := "crash-after"
	if kind == "lost-control-reply" {
		mode = "after"
	}
	// The only publish in the old storage during a migration is its Control;
	// every copy goes to the new one.
	d.Store.Arm(Fault{Method: "publish", At: 1, Mode: mode, Home: true})
	err := catchCrash(func() error { return d.App.ChangeStorage(ctx, next) })
	hits := d.Store.faultHits
	d.Store.Arm(Fault{})
	if hits != 1 || err == nil {
		return fmt.Errorf("migration fault not reached: %v hits=%d", err, hits)
	}
	if mode == "crash-after" {
		w.Restart(0)
	}
	if got, e := w.storageOf(0); e != nil || got != simulationStorage {
		return fmt.Errorf("an interrupted migration saved enbu.toml: %s %v", got, e)
	}
	if e := w.Devices[0].App.ChangeStorage(ctx, next); e != nil {
		return fmt.Errorf("retrying the migration: %w", e)
	}
	if e := w.Devices[1].App.AddVariable(ctx, app.Env("default"), "", "RESUMED", "yes"); e != nil {
		return e
	}
	w.Model["default"]["RESUMED"] = "yes"
	return w.agreeOnStorage(ctx, next)
}
