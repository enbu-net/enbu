package simulation

import (
	"context"
	"fmt"
	"reflect"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/wsp"
)

type ConcurrentCase struct {
	Left, Right string
	SameKey     bool
	Devices     []int
	Compact     bool
}

var ConcurrentOperations = []string{"edit", "delete", "import", "sync"}

// ConcurrentCase forces both writers to the publication boundary. Different
// keys must compose; different changes to the same key must remain a conflict.
func (w *World) ConcurrentCase(ctx context.Context, c ConcurrentCase) error {
	ctx = wsp.WithSerialHeadReads(ctx)
	devices := c.Devices
	if len(devices) == 0 {
		devices = []int{0, 1}
	}
	if len(devices) != 2 || devices[0] == devices[1] || devices[0] < 0 || devices[1] < 0 || devices[0] >= len(w.Devices) || devices[1] >= len(w.Devices) {
		return fmt.Errorf("invalid concurrent devices %v", devices)
	}
	if c.Right == "compact" {
		if err := w.Devices[0].App.SetRole(ctx, w.Devices[devices[1]].ID, "admin", "", true); err != nil {
			return err
		}
	}
	base := clone(w.Model["default"])
	base["K0"], base["K1"], base["UNRELATED"] = "original", "original", "kept"
	if c.Left == "add" && c.Right == "add" {
		delete(base, "K0")
		delete(base, "K1")
	}
	restoreIndex := 0
	if c.Left == "restore" || c.Right == "restore" {
		historical := clone(base)
		historical["K0"] = "historical"
		if _, err := w.Devices[0].App.ImportVariables(ctx, app.Env("default"), historical, true); err != nil {
			return err
		}
		// Earlier workflow steps may already have history. Restore the snapshot
		// just created for this case rather than assuming it is always index one.
		history, err := w.Devices[0].App.ListHistory(ctx, "default")
		if err != nil {
			return err
		}
		if len(history) == 0 {
			return fmt.Errorf("restore fixture created no history")
		}
		restoreIndex = history[len(history)-1].Index
	}
	if _, err := w.Devices[0].App.ImportVariables(ctx, app.Env("default"), base, true); err != nil {
		return err
	}
	w.Model["default"] = clone(base)
	if c.Compact {
		if devices[0] == 0 || devices[1] == 0 {
			return fmt.Errorf("compactor must be a distinct actor")
		}
		if err := w.Devices[0].App.SyncEnvironment(ctx, "default"); err != nil {
			return err
		}
	}
	kinds := []string{c.Left, c.Right}
	keys := []string{"K0", "K1"}
	if c.SameKey {
		keys[1] = "K0"
	}
	values := []string{"left", "right"}
	ops := make([]func(int) error, 2)
	for i, kind := range kinds {
		if kind == "restore" {
			keys[i], values[i] = "K0", "historical"
		}
		ops[i] = func(actor int) error {
			a := w.Devices[actor].App
			switch kind {
			case "add":
				return a.AddVariable(ctx, app.Env("default"), "", keys[i], values[i])
			case "edit":
				return a.EditVariable(ctx, app.Env("default"), "", keys[i], values[i])
			case "delete":
				return a.DeleteVariable(ctx, app.Env("default"), "", keys[i])
			case "import":
				_, err := a.ImportVariables(ctx, app.Env("default"), map[string]string{keys[i]: values[i]}, true)
				return err
			case "sync":
				return a.SyncEnvironment(ctx, "default")
			case "restore":
				return a.RestoreHistory(ctx, "default", restoreIndex)
			case "compact":
				result, err := a.CompactHistory(ctx, "default", 1)
				if err == nil && result.Removed == 0 {
					return fmt.Errorf("concurrent compaction removed no historical revision")
				}
				return err
			default:
				return fmt.Errorf("unknown concurrent operation %s", kind)
			}
		}
	}
	conflict := c.SameKey && c.Left != "sync" && c.Right != "sync" && (c.Left != "delete" || c.Right != "delete") && (c.Left != "restore" || c.Right != "restore")
	if c.Compact {
		devices = append(append([]int(nil), devices...), 0)
		ops = append(ops, func(actor int) error {
			result, err := w.Devices[actor].App.CompactHistory(ctx, "default", 1)
			if err == nil && result.Removed == 0 {
				return fmt.Errorf("generated compaction removed no revision")
			}
			return err
		})
	}
	results, err := w.runDeviceBatch(ctx, "publish", devices, ops)
	if err != nil {
		return err
	}
	if err := validateConcurrentResults(c, conflict, results); err != nil {
		return err
	}
	if conflict {
		for _, d := range w.Devices {
			if _, err := d.App.ListVariables(ctx, "default", ""); requireCode(err, apperr.CodeEditConflict) != nil {
				return fmt.Errorf("conflicting %+v was readable: %v", c, err)
			}
		}
		set, err := w.Devices[0].App.ListConflicts(ctx, "default")
		if err != nil {
			return err
		}
		if len(set.Conflicts) != 1 || set.Conflicts[0].Key != "K0" {
			return fmt.Errorf("unexpected conflict set %+v", set)
		}
		wantCandidates := map[app.ConflictCandidate]bool{}
		for index, kind := range kinds {
			candidate := app.ConflictCandidate{Value: values[index]}
			if kind == "delete" {
				candidate = app.ConflictCandidate{Deleted: true}
			}
			wantCandidates[candidate] = true
		}
		gotCandidates := map[app.ConflictCandidate]bool{}
		for _, candidate := range set.Conflicts[0].Candidates {
			gotCandidates[candidate] = true
		}
		if !reflect.DeepEqual(gotCandidates, wantCandidates) {
			return fmt.Errorf("lost conflict candidate: got %v want %v", gotCandidates, wantCandidates)
		}
		if err := w.Devices[0].App.ResolveConflicts(ctx, "default", set.Heads, []app.ConflictChoice{{Key: "K0", Value: "resolved"}}); err != nil {
			return err
		}
		w.Model["default"]["K0"] = "resolved"
	} else {
		for i, kind := range kinds {
			switch kind {
			case "add", "edit", "import", "restore":
				w.Model["default"][keys[i]] = values[i]
			case "delete":
				delete(w.Model["default"], keys[i])
			}
		}
	}
	if err := w.Tape.Observe("concurrent-case", c, conflict); err != nil {
		return err
	}
	return w.Check(ctx, "default")
}

func validateConcurrentResults(c ConcurrentCase, conflict bool, results []error) error {
	want := 2
	if c.Compact {
		want++
	}
	if len(results) != want {
		return fmt.Errorf("concurrent result count %d, want %d", len(results), want)
	}
	for index, result := range results {
		if c.Compact && index == len(results)-1 && ErrorCode(result) == string(apperr.CodeConflict) {
			// Sibling heads can stop compaction without a conflicting secret value.
			continue
		}
		if result != nil && (!conflict || ErrorCode(result) != string(apperr.CodeEditConflict)) {
			return fmt.Errorf("concurrent %+v: %w", c, result)
		}
	}
	return nil
}
