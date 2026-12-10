package simulation

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/identity"
)

// The real key store's hardware/UI failure is outside DST, but the App's
// response to a temporarily unavailable backend is part of the team contract.
type lockedDeviceKeys struct{ *Keys }

func (k lockedDeviceKeys) Create(context.Context, string) (*identity.Device, identity.PublicInfo, string, error) {
	return nil, identity.PublicInfo{}, "", &identity.UnavailableError{Reason: "simulated locked key store"}
}
func (k lockedDeviceKeys) Load(context.Context, string) (*identity.Device, error) {
	return nil, &identity.UnavailableError{Reason: "simulated locked key store"}
}

func (w *World) LockedDevice(ctx context.Context) error {
	d := w.Devices[1]
	path := filepath.Join(d.App.RepositoryDir, ".env")
	original := []byte("LOCAL_ONLY=personal\nBASE=old\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		return err
	}
	d.App.Identities = lockedDeviceKeys{d.Keys}
	for _, op := range []struct {
		name string
		run  func() error
	}{
		{"init", func() error { _, err := d.App.InitializeRepository(ctx, app.InitOptions{}); return err }},
		{"read", func() error { _, err := d.App.ListVariables(ctx, "default", ""); return err }},
		{"write", func() error { return d.App.EditVariable(ctx, app.Env("default"), "", "BASE", "must-not-commit") }},
		{"pull", func() error { return pullAll(ctx, d.App, "default") }},
		{"sync", func() error { return app.SyncEnvironment(ctx, d.App, "default") }},
	} {
		err := op.run()
		if check := requireCode(err, apperr.CodeIdentityUnavailable); check != nil {
			return fmt.Errorf("locked device %s: %w", op.name, check)
		}
		if err := w.Tape.Observe("locked-device-denial", op.name, ErrorCode(err)); err != nil {
			return err
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if string(got) != string(original) {
		return fmt.Errorf("locked pull modified local file")
	}
	if err := w.Devices[0].App.EditVariable(ctx, app.Env("default"), "", "BASE", "teammate-while-locked"); err != nil {
		return err
	}
	w.Model["default"]["BASE"] = "teammate-while-locked"
	// Restart and unlock the backend, retaining only its durable synthetic keys.
	w.Restart(1)
	if err := w.Check(ctx, "default"); err != nil {
		return err
	}
	if err := w.Devices[1].App.AddVariable(ctx, app.Env("default"), "", "AFTER_UNLOCK", "kept"); err != nil {
		return err
	}
	w.Model["default"]["AFTER_UNLOCK"] = "kept"
	// The file here is not one enbu wrote: taking the team's state replaces it.
	if _, err := w.Devices[1].App.PullToFolder(ctx, "default", app.PullOptions{Replace: true, ConfirmAll: true}); err != nil {
		return err
	}
	expected := clone(w.Model["default"])
	if err := w.checkOutput("unlocked-file", path, expected); err != nil {
		return err
	}
	return w.Check(ctx, "default")
}
