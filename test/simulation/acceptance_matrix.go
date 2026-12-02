package simulation

import (
	"context"
	"fmt"
	"reflect"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

type AcceptanceCase struct {
	AfterReadmission bool
	Restart          bool
	Admin            bool
}

// changeFixtureControl deliberately isolates the acceptance protocol from the
// application's automatic re-encryption. Otherwise its takeover masks the
// distinction between an observer's old and new acceptance epochs.
func (w *World) changeFixtureControl(ctx context.Context, mutate func(*wsp.Control) error) (*wsp.Verified, error) {
	d := w.Devices[0]
	cfg, err := config.LoadProjectFrom(d.App.RepositoryDir)
	if err != nil {
		return nil, err
	}
	view, err := wsp.LoadControl(ctx, d.Store, cfg.WorkspaceID, digest.Digest(cfg.ControlGenesis), nil)
	if err != nil {
		return nil, err
	}
	if mutate == nil {
		return view.Head()
	}
	signer, err := d.Keys.Signer(cfg.WorkspaceID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = signer.Close() }()
	head, err := wsp.UpdateControl(ctx, d.Store, view, signer, mutate)
	if err != nil {
		return nil, err
	}
	if err := w.Tape.Observe("fixture-control-epoch", nil, head.Digest); err != nil {
		return nil, err
	}
	return head, nil
}

func (w *World) AcceptanceCase(ctx context.Context, c AcceptanceCase) error {
	ctx = wsp.WithSerialHeadReads(ctx)
	root, err := w.publishMergeNode(ctx, 0, map[string]string{"BASE": "kept"})
	if err != nil {
		return err
	}
	w.Model["default"] = map[string]string{"BASE": "kept"}
	if err := w.Devices[0].App.CreateEnvironment(ctx, "prod"); err != nil {
		return err
	}
	if err := w.Share(0); err != nil {
		return err
	}
	if err := w.Devices[0].App.AddVariable(ctx, app.Env("prod"), "", "SENTINEL", "unchanged"); err != nil {
		return err
	}
	w.Model["prod"] = map[string]string{"SENTINEL": "unchanged"}
	if err := w.Check(ctx, "default"); err != nil {
		return err
	}
	if err := w.Check(ctx, "prod"); err != nil {
		return err
	}
	old, err := w.changeFixtureControl(ctx, nil)
	if err != nil {
		return err
	}
	observer, ok := old.Principal(signing.DeviceID(w.Devices[1].ID))
	if !ok {
		return fmt.Errorf("observer missing from bootstrap")
	}
	if c.Admin {
		old, err = w.changeFixtureControl(ctx, func(next *wsp.Control) error {
			for i := range next.Principals {
				if next.Principals[i].ID == observer.ID {
					next.SetBinding(wsp.Binding{Device: next.Principals[i].ID, Role: "admin"}, true)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	values := map[string]string{"BASE": "kept", "AUTHOR": "accepted value"}
	if _, err := w.publishNodeAtControl(ctx, 2, old.Digest, values, root.Rev); err != nil {
		return err
	}
	checkObserver := func(want map[string]string) error {
		got, err := w.Devices[1].App.ListVariables(ctx, "default", "")
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(got, want) {
			return &Violation{Kind: "acceptance-epoch", Detail: fmt.Errorf("case %+v got %v want %v", c, got, want)}
		}
		return w.Tape.Observe("observer-accepted", c, got)
	}
	if !c.AfterReadmission {
		if err := checkObserver(values); err != nil {
			return err
		}
	}
	remove := func(id string) func(*wsp.Control) error {
		return func(next *wsp.Control) error {
			next.RemovePrincipal(signing.DeviceID(id))
			return nil
		}
	}
	if _, err := w.changeFixtureControl(ctx, remove(w.Devices[1].ID)); err != nil {
		return err
	}
	if _, err := w.Devices[1].App.ListVariables(ctx, "default", ""); requireCode(err, apperr.CodeNotMember) != nil {
		return fmt.Errorf("removed observer read: %v", err)
	}
	if err := requireCode(w.Devices[1].App.AddVariable(ctx, app.Env("prod"), "", "DENIED", "x"), apperr.CodeNotMember); err != nil {
		return err
	}
	if _, err := w.changeFixtureControl(ctx, func(next *wsp.Control) error {
		next.Principals = append(next.Principals, observer)
		next.SetBinding(wsp.Binding{Device: observer.ID, Role: "member"}, true)
		if c.Admin {
			next.SetBinding(wsp.Binding{Device: observer.ID, Role: "admin"}, true)
		}
		return nil
	}); err != nil {
		return err
	}
	if c.AfterReadmission {
		if err := checkObserver(values); err != nil {
			return err
		}
	}
	if c.Restart {
		w.Restart(1)
	}
	if _, err := w.changeFixtureControl(ctx, remove(w.Devices[2].ID)); err != nil {
		return err
	}
	if _, err := w.Devices[2].App.ListVariables(ctx, "default", ""); requireCode(err, apperr.CodeNotMember) != nil {
		return fmt.Errorf("removed author read: %v", err)
	}
	// The fixture removes the author without vouching for its head
	// (Control.Takeovers), so every device sets the head aside, whatever it
	// had accepted and whenever.
	want := map[string]string{"BASE": "kept"}
	if err := checkObserver(want); err != nil {
		return err
	}
	if err := w.Devices[1].App.SyncEnvironment(ctx, "default"); err != nil {
		return err
	}
	w.Model["default"] = clone(want)
	// Re-admitting the author must not revive the old branch that an observer
	// accepted before its own removal. Fresh author writes must still work.
	if _, err := w.Devices[2].App.InitializeRepository(ctx, app.InitOptions{}); err != nil {
		return err
	}
	if err := w.Devices[0].App.ApproveMember(ctx, w.Devices[2].ID, ""); err != nil {
		return err
	}
	if err := w.Check(ctx, "default"); err != nil {
		return err
	}
	if err := w.Check(ctx, "prod"); err != nil {
		return err
	}
	if err := w.Devices[2].App.AddVariable(ctx, app.Env("default"), "", "FRESH", "new epoch"); err != nil {
		return err
	}
	w.Model["default"]["FRESH"] = "new epoch"
	if _, err := w.Devices[0].App.CompactHistory(ctx, "default", 1); err != nil {
		return err
	}
	for i := range w.Devices {
		w.Restart(i)
	}
	if err := w.Check(ctx, "prod"); err != nil {
		return err
	}
	return w.Check(ctx, "default")
}
