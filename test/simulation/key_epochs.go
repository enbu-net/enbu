package simulation

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// KeyEpochs are the key rotation cases. Each one changes who reads while
// writes, rotations and faults interleave, then checks what each device's
// own key reaches in storage, with no help from the app (keyInvariants).
var KeyEpochs = []string{
	// An admin removes a member while another member writes.
	"remove-versus-write",
	// Two admins remove different members at once, so both rotate the key
	// from the same head and the Control forks.
	"remove-two",
	// A write after a removal crashes right after publishing the new key,
	// and the retry must reuse or replace it without losing the rotation.
	"crash-after-rotation",
	// The publish of the new key is lost on the way back; the write fails
	// and the next one must still rotate.
	"lost-rotation",
	// A removed member comes back and must read what was written while it
	// was away, through the chain the approval adds.
	"rejoin",
}

// KeyEpoch runs one KeyEpochs case on a bootstrapped world of at least four
// devices, device 0 the founding admin.
func (w *World) KeyEpoch(ctx context.Context, kind string) error {
	ctx = wsp.WithSerialHeadReads(ctx)
	a, b := w.Devices[0].App, w.Devices[1].App
	if err := a.AddVariable(ctx, app.Env("default"), "", "BEFORE", "seen-by-all"); err != nil {
		return err
	}
	w.Model["default"]["BEFORE"] = "seen-by-all"
	removed := map[int]bool{}
	switch kind {
	case "remove-versus-write":
		results, err := w.runBatch(ctx, "publish", []func(int) error{
			func(int) error { return a.RemoveMember(ctx, w.Devices[2].ID) },
			func(int) error {
				return b.EditVariable(ctx, app.Env("default"), "", "BEFORE", "written-during-removal")
			},
		})
		if err != nil {
			return err
		}
		removed[2] = true
		for _, r := range results {
			if r != nil && ErrorCode(r) != string(apperr.CodeEditConflict) && ErrorCode(r) != string(apperr.CodeReencryptIncomplete) {
				return fmt.Errorf("remove versus write: %w", r)
			}
		}
		// Whatever the order, one more write settles the value everyone reads.
		if err := a.EditVariable(ctx, app.Env("default"), "", "BEFORE", "after-removal"); err != nil && requireCode(err, apperr.CodeEditConflict) != nil {
			return err
		}
		if err := w.settle(ctx, a, "default", "BEFORE", "after-removal"); err != nil {
			return err
		}
	case "remove-two":
		if err := a.SetRole(ctx, w.Devices[1].ID, "admin", "", true); err != nil {
			return err
		}
		results, err := w.runBatch(ctx, "publish-keys", []func(int) error{
			func(int) error { return a.RemoveMember(ctx, w.Devices[2].ID) },
			func(int) error { return b.RemoveMember(ctx, w.Devices[3].ID) },
		})
		if err != nil {
			return err
		}
		removed[2], removed[3] = true, true
		for i, r := range results {
			switch ErrorCode(r) {
			case "", string(apperr.CodeControlForked), string(apperr.CodeReencryptIncomplete):
			case string(apperr.CodeConflict):
				// The other removal moved the members under it: retry, as a
				// person would on this error.
				target := []int{2, 3}[i]
				if err := a.RemoveMember(ctx, w.Devices[target].ID); err != nil && requireCode(err, apperr.CodeInvalidArgument) != nil {
					return fmt.Errorf("retrying removal of %d: %w", target, err)
				}
			default:
				return fmt.Errorf("concurrent removals: %w", r)
			}
		}
		if err := w.settle(ctx, a, "default", "BEFORE", "after-both-removals"); err != nil {
			return err
		}
	case "crash-after-rotation", "lost-rotation":
		mode := "crash-after"
		if kind == "lost-rotation" {
			mode = "after"
		}
		// The removal publishes its Control, then rotates the key of each
		// environment it re-encrypts: the first rotation fails.
		w.Devices[0].Store.Arm(Fault{Method: "publish-keys", At: 1, Mode: mode})
		err := catchCrash(func() error { return a.RemoveMember(ctx, w.Devices[2].ID) })
		hits := w.Devices[0].Store.faultHits
		w.Devices[0].Store.Arm(Fault{})
		removed[2] = true
		if hits != 1 {
			return fmt.Errorf("rotation fault was not injected exactly once (%d)", hits)
		}
		if !errors.Is(err, ErrCrash) && !errors.Is(err, ErrOffline) {
			return fmt.Errorf("faulted rotation: expected the injected failure, got %v", err)
		}
		if kind == "crash-after-rotation" {
			w.Restart(0)
			a = w.Devices[0].App
		}
		// The next write must not reuse a key the removed device holds.
		if err := a.EditVariable(ctx, app.Env("default"), "", "BEFORE", "after-faulted-rotation"); err != nil {
			return fmt.Errorf("write after the faulted rotation: %w", err)
		}
		w.Model["default"]["BEFORE"] = "after-faulted-rotation"
	case "rejoin":
		if err := a.RemoveMember(ctx, w.Devices[2].ID); err != nil {
			return err
		}
		if err := a.EditVariable(ctx, app.Env("default"), "", "BEFORE", "while-away"); err != nil {
			return err
		}
		w.Model["default"]["BEFORE"] = "while-away"
		if err := w.keyInvariants(ctx, map[int]bool{2: true}); err != nil {
			return fmt.Errorf("while away: %w", err)
		}
		if _, err := w.Devices[2].App.InitializeRepository(ctx, app.InitOptions{}); err != nil {
			return err
		}
		if err := a.ApproveMember(ctx, w.Devices[2].ID, ""); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown key epoch case %q", kind)
	}
	if err := w.keyInvariants(ctx, removed); err != nil {
		return err
	}
	return w.checkMembers(ctx, removed)
}

// checkMembers is Check for every environment of the model, with the
// removed devices refused instead of reading.
func (w *World) checkMembers(ctx context.Context, removed map[int]bool) error {
	for _, env := range slices.Sorted(maps.Keys(w.Model)) {
		mayRead, err := w.readers(ctx, env)
		if err != nil {
			return err
		}
		for i, d := range w.Devices {
			got, err := d.App.ListVariables(ctx, env, "")
			if te := w.Tape.Observe("operation", []any{"check-members", []any{i, env, removed[i]}}, []any{got, ErrorCode(err)}); te != nil {
				return te
			}
			if removed[i] {
				if e := requireCode(err, apperr.CodeNotMember); e != nil {
					return fmt.Errorf("removed device %d read %s: %w", i, env, e)
				}
				continue
			}
			if !mayRead(i) {
				if len(got) != 0 || requireCode(err, apperr.CodeEnvironmentMissing) != nil && requireCode(err, apperr.CodeAccessDenied) != nil {
					return &Violation{Kind: "check/denied/" + env, Detail: fmt.Errorf("device %d read what the policy denies: %v %v", i, got, err)}
				}
				continue
			}
			if err != nil {
				return &Violation{Kind: "check/read/" + env + "/" + ErrorCode(err), Detail: fmt.Errorf("device %d: %w", i, err)}
			}
			if want := w.Model[env]; !maps.Equal(got, want) {
				return &Violation{Kind: "model/" + env, Detail: fmt.Errorf("device %d env %s: got %v want %v", i, env, got, want)}
			}
		}
	}
	return nil
}

// settle writes value to key from a, resolving any conflict the case left,
// and records it as what every member must read.
func (w *World) settle(ctx context.Context, a *app.App, env, key, value string) error {
	for range 3 {
		err := a.EditVariable(ctx, app.Env(env), "", key, value)
		if err == nil {
			w.Model[env][key] = value
			return nil
		}
		if requireCode(err, apperr.CodeEditConflict) != nil {
			return err
		}
		set, err := a.ListConflicts(ctx, env)
		if err != nil {
			return err
		}
		var choices []app.ConflictChoice
		for _, c := range set.Conflicts {
			choices = append(choices, app.ConflictChoice{Key: c.Key, Value: value})
		}
		if err := a.ResolveConflicts(ctx, env, set.Heads, choices); err != nil && requireCode(err, apperr.CodeEditConflict) != nil {
			return err
		}
	}
	return fmt.Errorf("could not settle %s/%s", env, key)
}

// keyInvariants checks, from storage alone, what each device's key reaches
// in every environment the model knows:
//
//   - a removed device reaches no revision written by someone whose Control
//     no longer lists it: nothing written after the author knew of a removal
//     is readable by the removed key;
//   - every current member reaches every revision, history included;
//   - a removed device still reaches some key it was given before (the
//     fixture keeps the threat that revocation cannot erase past knowledge).
func (w *World) keyInvariants(ctx context.Context, removed map[int]bool) error {
	store := w.Devices[0].Store
	cfg, err := config.LoadProjectFrom(w.Devices[0].App.RepositoryDir)
	if err != nil {
		return err
	}
	view, err := wsp.LoadControl(ctx, store, cfg.WorkspaceID, digest.Digest(cfg.ControlGenesis), nil)
	if err != nil {
		return err
	}
	head, err := view.Head()
	if err != nil {
		return err
	}
	resources, err := w.modelResources(ctx)
	if err != nil {
		return err
	}
	for _, resource := range resources {
		sv, err := wsp.LoadStates(ctx, store, view, cfg.WorkspaceID, resource)
		if err != nil {
			return err
		}
		for i, d := range w.Devices {
			id, err := d.Keys.Load(ctx, cfg.WorkspaceID)
			if err != nil {
				return err
			}
			keys, err := reachableKeys(ctx, store, view, cfg.WorkspaceID, resource, id.Identity)
			_ = id.Close()
			if err != nil {
				return err
			}
			_, member := head.Principal(signing.DeviceID(d.ID))
			for _, rev := range slices.Sorted(maps.Keys(sv.States)) {
				st := sv.States[rev]
				written, ok := view.Get(st.Control)
				if !ok {
					return fmt.Errorf("revision %s names a Control the view lacks", rev)
				}
				_, listed := written.Principal(signing.DeviceID(d.ID))
				_, reaches := keys[st.Keys]
				switch {
				case removed[i] && !listed && reaches:
					return fmt.Errorf("removed device %d reaches %s in %s, written after its removal", i, rev, resource)
				case member && !removed[i] && !reaches:
					return fmt.Errorf("member %d cannot reach %s in %s", i, rev, resource)
				}
			}
		}
	}
	// A removed key still opens what it was given before its removal.
	for i := range removed {
		id, err := w.Devices[i].Keys.Load(ctx, cfg.WorkspaceID)
		if err != nil {
			return err
		}
		resource := cfg.Resource("default")
		keys, err := reachableKeys(ctx, store, view, cfg.WorkspaceID, resource, id.Identity)
		_ = id.Close()
		if err != nil {
			return err
		}
		if len(keys) == 0 {
			return fmt.Errorf("the fixture lost removed device %d's past keys", i)
		}
	}
	return nil
}

// modelResources lists the resources of the environments the model knows.
func (w *World) modelResources(ctx context.Context) ([]string, error) {
	var out []string
	for _, env := range slices.Sorted(maps.Keys(w.Model)) {
		resource, err := w.resourceOf(ctx, w.Devices[0].App, env)
		if err != nil {
			return nil, err
		}
		out = append(out, resource)
	}
	return out, nil
}
