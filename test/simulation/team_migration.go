package simulation

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"

	"github.com/enbu-net/enbu/app"

	"github.com/enbu-net/enbu/pkg/config"
)

// TeamMigration models a device offline across a production migration: a
// rename, then the old name reused. History stays with each incarnation.
func (w *World) TeamMigration(ctx context.Context) error {
	a, b := w.Devices[0].App, w.Devices[1].App
	if err := a.CreateEnvironment(ctx, "staging"); err != nil {
		return err
	}
	if err := w.Share(0); err != nil {
		return err
	}
	if err := b.SwitchEnvironment(ctx, "staging"); err != nil {
		return err
	}
	if err := a.AddVariable(ctx, app.Env("staging"), "", "ENDPOINT", "old-service"); err != nil {
		return err
	}
	if err := a.AddVariable(ctx, app.Env("staging"), "", "RETIRED", "remove-me"); err != nil {
		return err
	}
	w.Model["staging"] = map[string]string{"ENDPOINT": "old-service", "RETIRED": "remove-me"}
	if err := w.Check(ctx, "staging"); err != nil {
		return err
	}
	if _, err := b.PullToFolder(ctx, "staging", app.PullOptions{ConfirmAll: true}); err != nil {
		return err
	}
	// The offline laptop misses the shared configuration change entirely.
	w.Devices[1].Store.Arm(Fault{Method: "*", At: 0, Mode: "partition"})
	if err := a.RenameEnvironment(ctx, "staging", "production"); err != nil {
		return err
	}
	if err := a.CreateEnvironment(ctx, "staging"); err != nil {
		return err
	}
	if err := a.AddVariable(ctx, app.Env("staging"), "", "ENDPOINT", "new-sandbox"); err != nil {
		return err
	}
	if err := a.EditVariable(ctx, app.Env("production"), "", "ENDPOINT", "released-service"); err != nil {
		return err
	}
	if err := a.DeleteVariable(ctx, app.Env("production"), "", "RETIRED"); err != nil {
		return err
	}
	// Do not compact yet: returning developers need history to classify .env keys
	// removed by their colleagues, including values edited locally.
	w.Model["production"] = map[string]string{"ENDPOINT": "released-service"}
	w.Model["staging"] = map[string]string{"ENDPOINT": "new-sandbox"}
	w.Devices[1].Store.Arm(Fault{})
	w.Restart(1)
	b = w.Devices[1].App
	// Names live in storage, so the device that missed the migration sees it
	// on its next read: the reused name addresses the new incarnation.
	for _, env := range []string{"production", "staging"} {
		got, err := b.ListVariables(ctx, env, "")
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(got, w.Model[env]) {
			return fmt.Errorf("returning device read a stale %s: %v", env, got)
		}
	}
	if err := b.AddVariable(ctx, app.Env("production"), "", "OFFLINE_WORK", "retained"); err != nil {
		return err
	}
	w.Model["production"]["OFFLINE_WORK"] = "retained"
	if err := w.Share(0); err != nil {
		return err
	}
	for _, env := range []string{"production", "staging"} {
		if err := w.Check(ctx, env); err != nil {
			return err
		}
	}
	// The renamed deployment's file follows its new name; the old one, which
	// enbu wrote and nobody changed, goes.
	output := filepath.Join(b.RepositoryDir, ".env.production")
	if _, err := b.PullToFolder(ctx, "production", app.PullOptions{ConfirmAll: true}); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(b.RepositoryDir, ".env.staging")); !os.IsNotExist(err) {
		return fmt.Errorf("the renamed environment's old file stayed: %v", err)
	}
	if err := w.checkOutput("migration-file", output, map[string]string{"ENDPOINT": "released-service", "OFFLINE_WORK": "retained"}); err != nil {
		return err
	}
	cfg, err := config.LoadProjectFrom(b.RepositoryDir)
	if err != nil {
		return err
	}
	if err := withEnvironments(ctx, b, cfg); err != nil {
		return err
	}
	if cfg.Resource("production") == cfg.Resource("staging") {
		return fmt.Errorf("migration reused resource identity")
	}
	// Switch deliberately and replace the generated file so production credentials
	// are absent from the recreated sandbox. Personal selection stays per device.
	if err := b.SwitchEnvironment(ctx, "staging"); err != nil {
		return err
	}
	if _, err := b.PullToFolder(ctx, "staging", app.PullOptions{Replace: true, ConfirmAll: true}); err != nil {
		return err
	}
	if err := w.checkOutput("migration-sandbox", filepath.Join(b.RepositoryDir, ".env.staging"), w.Model["staging"]); err != nil {
		return err
	}
	for _, env := range []string{"production", "staging"} {
		if _, err := a.CompactHistory(ctx, env, 1); err != nil {
			return err
		}
	}
	for i := range w.Devices {
		w.Restart(i)
	}
	for _, env := range []string{"production", "staging", "default"} {
		if err := w.Check(ctx, env); err != nil {
			return err
		}
	}
	return nil
}
