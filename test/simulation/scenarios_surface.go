package simulation

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/environment"
)

func (w *World) scenarioPublicSurface(ctx context.Context, a, b *app.App) error {
	migrationApp := *a
	migrationRuntime := *a.Runtime
	migrationRuntime.StorageURL = ""
	migrationApp.Runtime = &migrationRuntime
	migrationCfg, e := config.LoadProjectFrom(a.RepositoryDir)
	if e != nil {
		return e
	}
	if e := migrationApp.ChangeStorage(ctx, migrationCfg.Storage); e != nil {
		return fmt.Errorf("unchanged storage: %w", e)
	}
	if e := requireCode(migrationApp.ChangeStorage(ctx, "invalid://destination"), apperr.CodeInvalidArgument); e != nil {
		return e
	}
	after, e := config.LoadProjectFrom(a.RepositoryDir)
	if e != nil || after.Storage != migrationCfg.Storage {
		return fmt.Errorf("failed migration changed config: %v", e)
	}
	if id, e := a.WorkspaceID(); e != nil {
		return e
	} else if other, e := a.ForRepository(a.RepositoryDir).WorkspaceID(); e != nil || other != id {
		return fmt.Errorf("the same repository through ForRepository: %s %v", other, e)
	}
	if got, e := a.DefaultStorageURL(ctx); e != nil || got != "oci://ghcr.io/team/workspace-enbu" {
		return fmt.Errorf("default storage: %s %v", got, e)
	}
	if _, _, e := a.CreateIdentity(ctx); e != nil {
		return e
	}
	if _, e := a.IdentityInfo(ctx); e != nil {
		return e
	}
	a.DiagnoseIdentity(ctx)
	start := len(w.Tape.Recording.Entries)
	report := a.Diagnose(ctx)
	if !report.Healthy {
		return fmt.Errorf("healthy workspace failed diagnosis: %+v", report.Checks)
	}
	if err := requireReadOnlyStorage(w.Tape.Recording.Entries[start:]); err != nil {
		return fmt.Errorf("diagnosis mutated storage: %w", err)
	}
	if err := w.Observe("diagnose", nil, report, nil); err != nil {
		return err
	}
	if _, e := a.IdentityInfo(ctx); e != nil {
		return e
	}
	if _, e := a.ListEnvironments(ctx); e != nil {
		return e
	}
	cfg, e := config.LoadProjectFrom(a.RepositoryDir)
	if e != nil {
		return e
	}
	defaultResource, e := environmentResource(ctx, a, "default")
	if e != nil {
		return e
	}
	if e := requireCode(a.SetRole(ctx, w.Devices[0].ID, "admin", "", false), apperr.CodeInvalidArgument); e != nil {
		return e
	}
	if e := requireCode(a.RemoveMember(ctx, w.Devices[0].ID), apperr.CodeInvalidArgument); e != nil {
		return e
	}
	if e := requireCode(a.CreateEnvironment(ctx, "default"), apperr.CodeEnvironmentExists); e != nil {
		return e
	}
	if _, e := a.DeleteEnvironment(ctx, "default", false); requireCode(e, apperr.CodeInvalidArgument) != nil {
		return fmt.Errorf("deleted the current environment: %v", e)
	}
	if e := requireCode(a.ApproveMember(ctx, "bad-id", ""), apperr.CodeInvalidArgument); e != nil {
		return e
	}
	if _, e := a.ImportVariables(ctx, app.Env("default"), map[string]string{"BASE": "overwrite"}, false); requireCode(e, apperr.CodeVariableExists) != nil {
		return fmt.Errorf("import conflict: %v", e)
	}
	target := app.EnvironmentTarget{WorkspaceID: cfg.WorkspaceID, Environment: "default", Incarnation: strings.TrimPrefix(defaultResource, environment.ResourcePrefix)}
	if _, e := a.ImportVariables(ctx, target, map[string]string{"BASE": "overwrite"}, false); requireCode(e, apperr.CodeVariableExists) != nil {
		return fmt.Errorf("screen import conflict: %v", e)
	}
	// A change from a screen of an environment since re-created writes nothing.
	stale := target
	stale.Incarnation = "replaced"
	if e := requireCode(a.AddVariable(ctx, stale, "", "STALE", "x"), apperr.CodeConflict); e != nil {
		return e
	}
	if e := requireCode(a.EditVariable(ctx, stale, "", "BASE", "x"), apperr.CodeConflict); e != nil {
		return e
	}
	if e := requireCode(a.DeleteVariable(ctx, stale, "", "BASE"), apperr.CodeConflict); e != nil {
		return e
	}
	if e := a.AddVariable(ctx, target, "", "SHOWN", "1"); e != nil {
		return e
	}
	if e := a.EditVariable(ctx, target, "", "SHOWN", "2"); e != nil {
		return e
	}
	if e := a.DeleteVariable(ctx, target, "", "SHOWN"); e != nil {
		return e
	}
	if e := setVariablesSurface(ctx, a, stale); e != nil {
		return e
	}
	// Files: refused paths and a stale screen write nothing; a new path
	// waits for the person, then a pull saves it and a deletion removes it.
	if e := requireCode(a.AddFile(ctx, app.Env("default"), ".git/hooks/pre-commit", []byte("x")), apperr.CodeFilePathInvalid); e != nil {
		return e
	}
	if e := requireCode(a.AddFile(ctx, stale, "stale.txt", []byte("x")), apperr.CodeConflict); e != nil {
		return e
	}
	if e := a.AddFile(ctx, target, "conf/app.json", []byte("{}")); e != nil {
		return e
	}
	if e := a.AddFile(ctx, app.Env("default"), "cert.pem", []byte("cert")); e != nil {
		return e
	}
	if files, e := a.ListFiles(ctx, "default"); e != nil || len(files) != 3 || files[0].Path != ".env" {
		return fmt.Errorf("files = %v, %v", files, e)
	}
	// The .env, never pulled here, waits like the other new paths.
	pulled, e := a.PullToFolder(ctx, "default", app.PullOptions{})
	if e != nil {
		return e
	}
	if len(pulled.Files.Pending) != 3 || len(pulled.Files.Written) != 0 {
		return fmt.Errorf("new paths written without confirmation: %+v", pulled.Files)
	}
	if pulled, e = a.PullToFolder(ctx, "default", app.PullOptions{Confirm: pulled.Files.Pending}); e != nil || len(pulled.Files.Written) != 3 {
		return fmt.Errorf("confirmed pull = %+v, %v", pulled, e)
	}
	// A change here shows in the status; a stale screen sends nothing, and
	// a push sends it.
	if e := os.WriteFile(filepath.Join(a.RepositoryDir, "conf", "app.json"), []byte(`{"k":1}`), 0o600); e != nil {
		return e
	}
	status, e := a.FileStatus(ctx, "default")
	if e != nil || len(status.Files) != 3 || status.Files[2].Path != "conf/app.json" || status.Files[2].State != app.FileChanged {
		return fmt.Errorf("status = %+v, %v", status, e)
	}
	if diffs, e := a.DiffFiles(ctx, "default", nil); e != nil || len(diffs) != 1 || diffs[0].Path != "conf/app.json" || diffs[0].HereLines == 0 || diffs[0].ThereLines != 0 {
		return fmt.Errorf("diff = %+v, %v", diffs, e)
	}
	if _, e := a.PushFiles(ctx, stale, app.PushOptions{}); requireCode(e, apperr.CodeConflict) != nil {
		return fmt.Errorf("stale push: %v", e)
	}
	if pushed, e := a.PushFiles(ctx, target, app.PushOptions{}); e != nil || len(pushed.Pushed) != 1 {
		return fmt.Errorf("push = %+v, %v", pushed, e)
	}
	if _, e := a.PushFiles(ctx, app.Env("default"), app.PushOptions{Paths: []string{"cert.pem"}}); e != nil {
		return e
	}
	// Removing keeps the copy here, and only a removal of a held file works.
	if e := requireCode(a.RemoveFiles(ctx, stale, []string{"cert.pem"}), apperr.CodeConflict); e != nil {
		return e
	}
	if e := a.AddFile(ctx, app.Env("default"), "gone.txt", []byte("x")); e != nil {
		return e
	}
	if e := a.RemoveFiles(ctx, target, []string{"gone.txt"}); e != nil {
		return e
	}
	if e := requireCode(a.RemoveFiles(ctx, app.Env("default"), []string{"gone.txt"}), apperr.CodeFileMissing); e != nil {
		return e
	}
	if e := a.RemoveFiles(ctx, target, []string{"conf/app.json"}); e != nil {
		return e
	}
	if e := a.RemoveFiles(ctx, app.Env("default"), []string{"cert.pem"}); e != nil {
		return e
	}
	if e := requireCode(a.RemoveFiles(ctx, app.Env("default"), []string{"cert.pem"}), apperr.CodeFileMissing); e != nil {
		return e
	}
	if pulled, e = a.PullToFolder(ctx, "default", app.PullOptions{}); e != nil || len(pulled.Files.Removed) != 0 { // rm keeps the copies here
		return fmt.Errorf("removal pull = %+v, %v", pulled, e)
	}
	return w.Check(ctx, "default")
}

func (w *World) scenarioFileOutput(ctx context.Context, a, b *app.App) error {
	if e := pullAll(ctx, a, "default"); e != nil {
		return e
	}
	path := filepath.Join(a.RepositoryDir, ".env")
	data, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	if !strings.Contains(string(data), "BASE=") {
		return fmt.Errorf("pull output missing BASE")
	}
	if e := os.WriteFile(path, []byte("invalid dotenv !!!"), 0600); e != nil {
		return e
	}
	// A file changed here is left alone, whatever it holds.
	kept, e := a.PullToFolder(ctx, "default", app.PullOptions{ConfirmAll: true})
	if e != nil {
		return e
	}
	if got, _ := os.ReadFile(path); string(got) != "invalid dotenv !!!" || len(kept.Files.Blocked) != 1 {
		return fmt.Errorf("pull replaced a file changed here: %+v", kept.Files)
	}
	if _, e := a.PullToFolder(ctx, "default", app.PullOptions{Replace: true, ConfirmAll: true}); e != nil {
		return e
	}
	data, _, count, pe := a.PullDotEnv(ctx, "default")
	if pe != nil || count != len(w.Model["default"]) || !strings.Contains(string(data), "BASE=") {
		return fmt.Errorf("pull bytes: count %d error %v", count, pe)
	}
	if e := runNamesSurface(ctx, a, b); e != nil {
		return e
	}
	return w.fileLifecycle(ctx)
}

// setVariablesSurface sets and unsets variables of a key-value file other
// than the environment's .env: a stale screen writes nothing, a new file
// starts with the variables set, and unsetting the last one removes it.
func setVariablesSurface(ctx context.Context, a *app.App, stale app.EnvironmentTarget) error {
	const path = "config/app.env"
	if _, e := a.SetVariables(ctx, stale, path, map[string]string{"PORT": "1"}, nil); requireCode(e, apperr.CodeConflict) != nil {
		return fmt.Errorf("stale set: %v", e)
	}
	if _, e := a.SetVariables(ctx, app.Env("default"), path, map[string]string{"bad name": "1"}, nil); requireCode(e, apperr.CodeVariableNameInvalid) != nil {
		return fmt.Errorf("invalid name: %v", e)
	}
	if _, e := a.SetVariables(ctx, app.Env("default"), path, map[string]string{"PORT": "8080", "HOST": "local"}, nil); e != nil {
		return e
	}
	values, e := a.ListVariables(ctx, "default", path)
	if e != nil {
		return e
	}
	if values["PORT"] != "8080" || values["HOST"] != "local" || len(values) != 2 {
		return fmt.Errorf("set variables read back as %v", values)
	}
	_, e = a.SetVariables(ctx, app.Env("default"), path, nil, []string{"PORT", "HOST"})
	return e
}

// runNamesSurface lets run pass a name on one device: it stays let there,
// whatever its case, and another device has let nothing.
func runNamesSurface(ctx context.Context, a, b *app.App) error {
	pulled, e := a.PullEnvironment(ctx, "default")
	if e != nil {
		return e
	}
	if _, e := a.RunNames(ctx, pulled, []string{"base"}); e != nil {
		return e
	}
	names, e := a.RunNames(ctx, pulled, nil)
	if e != nil || !names["BASE"] || len(names) != 1 {
		return fmt.Errorf("run names = %v, %v", names, e)
	}
	other, e := b.PullEnvironment(ctx, "default")
	if e != nil {
		return e
	}
	if names, e := b.RunNames(ctx, other, nil); e != nil || len(names) != 0 {
		return fmt.Errorf("another device's run names = %v, %v", names, e)
	}
	return nil
}
