package simulation

import (
	"context"
	"fmt"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/config"
)

// refound has the admin found the workspace again at next while the team
// works: a write lands before, the admin's copy carries it, and a device that
// sleeps through the move follows it on its next write. Every device must end
// in the new storage under one genesis, reading every acknowledged write.
func (w *World) refound(ctx context.Context, next string) error {
	admin := w.Devices[0].App
	if err := w.Devices[2].App.AddVariable(ctx, app.Env("default"), "", "BEFORE", "refound"); err != nil {
		return err
	}
	w.Model["default"]["BEFORE"] = "refound"
	usage, err := admin.ControlUsage(ctx)
	if err != nil {
		return err
	}
	if usage.Controls == 0 || usage.NearLimit {
		return &Violation{Kind: "refound/usage", Detail: fmt.Errorf("usage %+v", usage)}
	}
	result, err := admin.RefoundWorkspace(ctx, next)
	if te := w.Tape.Observe("operation", []any{"refound", 0, next}, []any{result, ErrorCode(err)}); te != nil {
		return te
	}
	if err != nil {
		return err
	}
	if result.Carried == 0 {
		return &Violation{Kind: "refound/carried", Detail: fmt.Errorf("result %+v", result)}
	}
	if err := w.Devices[1].App.AddVariable(ctx, app.Env("default"), "", "AFTER", "refound"); err != nil {
		return err
	}
	w.Model["default"]["AFTER"] = "refound"
	if err := w.agreeOnStorage(ctx, next); err != nil {
		return err
	}
	for i, d := range w.Devices {
		cfg, err := config.LoadProjectFrom(d.App.RepositoryDir)
		if err != nil {
			return err
		}
		if cfg.ControlGenesis != result.ControlGenesis {
			return &Violation{Kind: "refound/genesis", Detail: fmt.Errorf("device %d trusts %s, want %s", i, cfg.ControlGenesis, result.ControlGenesis)}
		}
	}
	return nil
}
