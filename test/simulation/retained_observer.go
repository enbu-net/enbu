package simulation

import (
	"context"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// RetainedObserver checks that what a device accepted decides nothing: a
// branch a reader accepted before its author's removal, which the removal did
// not vouch for (the founder never saw it), is set aside by every device, the
// reader that accepted it included, warm cache or cold.
func (w *World) RetainedObserver(ctx context.Context, cold bool) error {
	if len(w.Devices) < 3 {
		return fmt.Errorf("retained observer needs three devices")
	}
	cfg, err := config.LoadProjectFrom(w.Devices[0].App.RepositoryDir)
	if err != nil {
		return err
	}
	scope := storage.StateScope(cfg.WorkspaceID, cfg.Resource("default"))
	list := func() ([]digest.Digest, error) { return w.Devices[2].Store.Discover(ctx, storage.KindState, scope) }
	before := maps.Clone(w.Model["default"])
	before["K0"], before["K1"], before["UNRELATED"] = "resolved", "original", "kept"
	if _, err := w.Devices[0].App.ImportVariables(ctx, app.Env("default"), before, true); err != nil {
		return err
	}
	w.Model["default"] = maps.Clone(before)
	if err := w.Check(ctx, "default"); err != nil {
		return err
	}
	refs, err := list()
	if err != nil {
		return err
	}
	// The retired branch changes K0 itself. A branch that only carried a
	// value forward would merge cleanly, so it could not compete.
	if err := w.Devices[2].App.EditVariable(ctx, app.Env("default"), "", "K0", "retained"); err != nil {
		return err
	}
	after, err := list()
	if err != nil {
		return err
	}
	var added []digest.Digest
	for _, ref := range after {
		if !slices.Contains(refs, ref) {
			added = append(added, ref)
		}
	}
	if len(added) != 1 {
		return fmt.Errorf("retired author published %d branches", len(added))
	}
	retired := added[0]
	accepted := maps.Clone(before)
	accepted["K0"] = "retained"
	got, err := w.Devices[1].App.ListVariables(ctx, "default", "")
	if err != nil || !reflect.DeepEqual(got, accepted) {
		return fmt.Errorf("observer did not accept pre-removal snapshot: %v", err)
	}
	// The founder has not accepted this otherwise valid publication. Its
	// temporary network view omits only that State, never the Control DAG.
	original := w.Devices[0].Store.Store
	w.Devices[0].Store.Store = hideObserverRevisions(original, storage.KindState, scope, []digest.Digest{retired})
	err = w.Devices[0].App.RemoveMember(ctx, w.Devices[2].ID)
	w.Devices[0].Store.Store = original
	if err != nil {
		return err
	}
	got, err = w.Devices[2].App.ListVariables(ctx, "default", "")
	if requireCode(err, apperr.CodeNotMember) != nil || got != nil {
		return fmt.Errorf("removed synchronizer retained read authority: %v", err)
	}
	if _, err := w.Devices[2].App.InitializeRepository(ctx, app.InitOptions{}); err != nil {
		return err
	}
	if err := w.Devices[0].App.ApproveMember(ctx, w.Devices[2].ID, ""); err != nil {
		return err
	}
	if err := w.Devices[0].App.EditVariable(ctx, app.Env("default"), "", "K0", "original"); err != nil {
		return err
	}
	refs, err = list()
	if err != nil {
		return err
	}
	results, err := w.runDeviceBatch(ctx, "publish", []int{0, 2}, []func(int) error{
		func(i int) error { return w.Devices[i].App.DeleteVariable(ctx, app.Env("default"), "", "K0") },
		func(i int) error {
			_, err := w.Devices[i].App.ImportVariables(ctx, app.Env("default"), map[string]string{"K1": "right"}, true)
			return err
		},
	})
	if err != nil {
		return err
	}
	for _, result := range results {
		if result != nil {
			return fmt.Errorf("current-author edit failed: %w", result)
		}
	}
	after, err = list()
	if err != nil {
		return err
	}
	var current []digest.Digest
	for _, ref := range after {
		if !slices.Contains(refs, ref) {
			current = append(current, ref)
		}
	}
	if len(current) != 2 {
		return fmt.Errorf("current writers published %d branches", len(current))
	}
	want := maps.Clone(before)
	delete(want, "K0")
	want["K1"] = "right"
	if cold {
		if err := os.RemoveAll(w.Devices[1].App.CacheDir()); err != nil {
			return err
		}
		w.Restart(1)
	}
	for i, d := range w.Devices {
		got, err := d.App.ListVariables(ctx, "default", "")
		if err != nil || !reflect.DeepEqual(got, want) {
			return fmt.Errorf("device %d kept the branch the removal set aside: %v %v", i, got, err)
		}
	}
	w.Model["default"] = want
	for i := range w.Devices {
		w.Restart(i)
		key := fmt.Sprintf("AFTER_RETAINED_%d", i)
		if err := w.Devices[i].App.AddVariable(ctx, app.Env("default"), "", key, "acknowledged"); err != nil {
			return err
		}
		w.Model["default"][key] = "acknowledged"
	}
	return w.Check(ctx, "default")
}
