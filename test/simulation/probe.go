package simulation

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// Probe explores a failure at one exact external call of a public operation.
// Both sides of an ambiguous commit are allowed before recovery; losing any
// other acknowledged data is never allowed.
type Probe struct {
	Operation string
	Fault     Fault
}

var ProbeOperations = []string{"add", "edit", "delete", "import", "sync", "pull", "pull-file", "history", "diff", "restore", "compact", "purge", "approve", "remove", "admin"}

func (w *World) Probe(ctx context.Context, p Probe) (map[string]int, error) {
	ctx = wsp.WithSerialHeadReads(ctx)
	a := w.Devices[0].App
	store := w.Devices[0].Store
	if e := a.AddVariable(ctx, app.Env("default"), "", "BASE", "original"); e != nil {
		return nil, e
	}
	if e := a.EditVariable(ctx, app.Env("default"), "", "BASE", "latest"); e != nil {
		return nil, e
	}
	before := map[string]string{"BASE": "latest"}
	after := clone(before)
	switch p.Operation {
	case "add", "import":
		after["NEXT"] = "new"
	case "edit":
		after["BASE"] = "edited"
	case "delete":
		delete(after, "BASE")
	case "restore":
		after["BASE"] = "original"
	}
	if p.Operation == "approve" {
		if e := a.RemoveMember(ctx, w.Devices[1].ID); e != nil {
			return nil, e
		}
		if _, e := w.Devices[1].App.InitializeRepository(ctx, app.InitOptions{}); e != nil {
			return nil, e
		}
	}
	if p.Operation == "purge" {
		if e := a.CreateEnvironment(ctx, "temporary"); e != nil {
			return nil, e
		}
		if e := a.AddVariable(ctx, app.Env("temporary"), "", "TEMP", "x"); e != nil {
			return nil, e
		}
		if e := a.SwitchEnvironment(ctx, "default"); e != nil {
			return nil, e
		}
	}
	filePath := filepath.Join(a.RepositoryDir, ".env")
	originalFile := []byte("BASE=old\nLOCAL_ONLY=mine\n")
	if p.Operation == "pull-file" {
		if err := os.WriteFile(filePath, originalFile, 0600); err != nil {
			return nil, err
		}
	}
	invoke := func() error {
		switch p.Operation {
		case "add":
			return a.AddVariable(ctx, app.Env("default"), "", "NEXT", "new")
		case "edit":
			return a.EditVariable(ctx, app.Env("default"), "", "BASE", "edited")
		case "delete":
			return a.DeleteVariable(ctx, app.Env("default"), "", "BASE")
		case "import":
			_, e := a.ImportVariables(ctx, app.Env("default"), map[string]string{"NEXT": "new"}, true)
			return e
		case "sync":
			return a.SyncEnvironment(ctx, "default")
		case "pull":
			_, e := a.PullEnvironment(ctx, "default")
			return e
		case "pull-file":
			// The file here is not one enbu wrote; replace takes the team's.
			_, err := a.PullToFolder(ctx, "default", app.PullOptions{Replace: true, ConfirmAll: true})
			return err
		case "history":
			_, e := a.ListHistory(ctx, "default")
			return e
		case "diff":
			_, e := a.DiffHistory(ctx, "default", 1, 2)
			return e
		case "restore":
			return a.RestoreHistory(ctx, "default", 1)
		case "compact":
			_, e := a.CompactHistory(ctx, "default", 1)
			return e
		case "purge":
			_, e := a.DeleteEnvironment(ctx, "temporary", true)
			return e
		case "approve":
			return a.ApproveMember(ctx, w.Devices[1].ID, "")
		case "remove":
			return a.RemoveMember(ctx, w.Devices[1].ID)
		case "admin":
			return a.SetRole(ctx, w.Devices[1].ID, "admin", "", true)
		default:
			return fmt.Errorf("unknown probe %s", p.Operation)
		}
	}
	if e := w.Tape.Observe("probe-start", p.Operation, nil); e != nil {
		return nil, e
	}
	store.Arm(p.Fault)
	parent := ctx
	var cancel context.CancelFunc
	if strings.HasPrefix(p.Fault.Mode, "context-") {
		ctx, cancel = context.WithCancel(ctx)
		store.cancel = cancel
	}
	result := catchCrash(invoke)
	hits := store.faultHits
	if cancel != nil {
		canceled := errors.Is(ctx.Err(), context.Canceled)
		cancel()
		store.cancel = nil
		ctx = parent // Recovery is a new request, not the canceled operation.
		if hits > 0 && (!canceled || !errors.Is(result, context.Canceled)) {
			return nil, fmt.Errorf("operation did not preserve actual cancellation: canceled=%t, result=%v", canceled, result)
		}
	}
	if p.Fault.Method == "" && result != nil {
		return nil, fmt.Errorf("baseline %s: %w", p.Operation, result)
	}
	counts := map[string]int{}
	maps.Copy(counts, store.calls)
	if e := w.Tape.Observe("probe-result", p, ErrorCode(result)); e != nil {
		return nil, e
	}
	store.Arm(Fault{})
	if p.Operation == "pull-file" {
		if result == nil {
			if err := w.checkOutput("successful-pull", filePath, map[string]string{"BASE": "latest"}); err != nil {
				return nil, err
			}
		} else {
			data, err := os.ReadFile(filePath)
			if err != nil {
				return nil, err
			}
			if string(data) != string(originalFile) {
				return nil, fmt.Errorf("failed pull modified the original output")
			}
			if err := w.Tape.Observe("failed-pull-output", nil, data); err != nil {
				return nil, err
			}
		}
	}
	if errors.Is(result, ErrCrash) {
		w.Restart(0)
		a = w.Devices[0].App
	}
	if p.Fault.Method != "" && hits == 0 {
		return nil, fmt.Errorf("unreached fault: %+v calls %v", p, counts)
	}
	got, e := a.ListVariables(ctx, "default", "")
	if e != nil {
		return nil, e
	}
	if err := w.Tape.Observe("probe-state", []any{before, after}, got); err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(got, before) && !reflect.DeepEqual(got, after) {
		return nil, fmt.Errorf("partial or lost acknowledged state after %+v: %v", p, got)
	}
	if result == nil && !reflect.DeepEqual(got, after) {
		return nil, fmt.Errorf("successful operation lost its effect: %+v", p)
	}
	// Retry only when the durable state says the effect has not committed.
	retry := !reflect.DeepEqual(got, after)
	switch p.Operation {
	case "approve", "remove", "admin":
		members, e := a.ListMembers(ctx)
		if e != nil {
			return nil, e
		}
		present, admin := false, false
		for _, m := range members {
			if m.DeviceID == w.Devices[1].ID {
				present, admin = true, m.ManagesMembers
			}
		}
		switch p.Operation {
		case "approve":
			retry = !present
		case "remove":
			retry = present
		case "admin":
			retry = !admin
		}
	case "purge":
		envs, e := a.ListEnvironments(ctx)
		if e != nil {
			return nil, e
		}
		for _, env := range envs {
			if env.Name == "temporary" {
				retry = true
			}
		}
	case "compact", "pull", "pull-file", "history", "diff", "sync":
		retry = result != nil
	}
	if result == nil && retry {
		return nil, fmt.Errorf("acknowledged %s had no durable effect", p.Operation)
	}
	if retry {
		if e := invoke(); e != nil {
			return nil, fmt.Errorf("recovery %+v: %w", p, e)
		}
	}
	if e := a.SyncEnvironment(ctx, "default"); e != nil {
		return nil, e
	}
	if p.Operation == "remove" {
		if _, e := w.Devices[1].App.InitializeRepository(ctx, app.InitOptions{}); e != nil {
			return nil, e
		}
		if e := a.ApproveMember(ctx, w.Devices[1].ID, ""); e != nil {
			return nil, e
		}
	}
	w.Model["default"] = after
	if e := w.Share(0); e != nil {
		return nil, e
	}
	if e := w.Check(ctx, "default"); e != nil {
		return nil, e
	}
	if p.Operation == "pull-file" {
		if err := w.checkOutput("recovered-pull", filePath, map[string]string{"BASE": "latest"}); err != nil {
			return nil, err
		}
	}
	return counts, nil
}

// pullAll writes every file of env, new paths included.
func pullAll(ctx context.Context, a *app.App, env string) error {
	_, err := a.PullToFolder(ctx, env, app.PullOptions{ConfirmAll: true})
	return err
}
