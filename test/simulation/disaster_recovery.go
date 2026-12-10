package simulation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/enbu-net/enbu/app"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
)

type recoveryFile struct {
	data []byte
	mode fs.FileMode
}

type recoveryDevice struct {
	files map[string]recoveryFile
	keys  map[string]*keyMaterial
}

func requireReadOnlyStorage(entries []Entry) error {
	for _, entry := range entries {
		if entry.Kind != "storage-request" {
			continue
		}
		var request struct{ Method string }
		if err := json.Unmarshal(entry.Output, &request); err != nil {
			return err
		}
		switch request.Method {
		case "discover", "scopes", "head", "blob":
		case "publish", "delete":
			return fmt.Errorf("recovery probe changed remote storage")
		default:
			return fmt.Errorf("unknown recorded storage request %q", request.Method)
		}
	}
	return nil
}

func copyRecoveryKeys(src map[string]*keyMaterial) map[string]*keyMaterial {
	out := make(map[string]*keyMaterial, len(src))
	for name, material := range src {
		clone := *material
		clone.signing = bytes.Clone(material.signing)
		out[name] = &clone
	}
	return out
}

func backupRecoveryDevice(d *Device) (recoveryDevice, error) {
	out := recoveryDevice{files: map[string]recoveryFile{}, keys: copyRecoveryKeys(d.Keys.workspaces)}
	err := filepath.WalkDir(d.App.RepositoryDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected nonregular recovery fixture")
		}
		rel, err := filepath.Rel(d.App.RepositoryDir, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		out.files[rel] = recoveryFile{data: data, mode: info.Mode().Perm()}
		return nil
	})
	return out, err
}

func (w *World) restoreRecoveryDevice(i int, backup recoveryDevice, cold bool) error {
	d := w.Devices[i]
	dir := d.App.RepositoryDir
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	for _, rel := range slices.Sorted(maps.Keys(backup.files)) {
		file := backup.files[rel]
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path, file.data, file.mode); err != nil {
			return err
		}
	}
	if cold {
		if err := os.RemoveAll(d.App.CacheDir()); err != nil {
			return err
		}
	}
	d.Keys.workspaces = copyRecoveryKeys(backup.keys)
	w.Restart(i)
	return w.Tape.Observe("restore-device-backup", []any{i, cold}, len(backup.files))
}

func (w *World) backupRecoveryStore(ctx context.Context) ([]storage.Object, error) {
	// List storage itself: reading environments would make a device accept
	// what the backup is about to roll back.
	s := w.Devices[0].Store
	stateScopes, err := s.Scopes(ctx)
	if err != nil {
		return nil, err
	}
	var out []storage.Object
	requests, err := s.DiscoverRequests(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range requests {
		head, err := s.FetchHead(ctx, storage.KindRequest, r.Scope, r.Rev)
		if err != nil {
			return nil, err
		}
		out = append(out, storage.Object{Kind: storage.KindRequest, Scope: r.Scope, Rev: r.Rev, Head: head})
	}
	for _, kind := range []storage.Kind{storage.KindControl, storage.KindState, storage.KindCompaction} {
		scopes := []string{""}
		if kind == storage.KindState || kind == storage.KindCompaction {
			scopes = stateScopes
		}
		for _, scope := range scopes {
			revs, err := s.Discover(ctx, kind, scope)
			if err != nil {
				return nil, err
			}
			for _, rev := range revs {
				head, err := s.FetchHead(ctx, kind, scope, rev)
				if err != nil {
					return nil, err
				}
				object := storage.Object{Kind: kind, Scope: scope, Rev: rev, Head: head}
				if kind == storage.KindState {
					blob, err := storage.ReadPayload(ctx, s, kind, scope, rev, storage.MaxPayloadBytes)
					if err != nil {
						return nil, err
					}
					object.Payload = blob
				}
				out = append(out, object)
			}
		}
	}
	return out, nil
}

func (w *World) restoreRecoveryStore(ctx context.Context, backup []storage.Object) error {
	current, err := w.backupRecoveryStore(ctx)
	if err != nil {
		return err
	}
	s := w.Devices[0].Store
	for _, object := range current {
		if err := s.Delete(ctx, object.Kind, object.Scope, object.Rev); err != nil {
			return err
		}
	}
	for _, object := range backup {
		if err := s.Publish(ctx, object); err != nil {
			return err
		}
	}
	return nil
}

// A retained checkpoint is a rollback witness. Rolling back every trusted
// checkpoint as well as storage removes that witness; signatures cannot prove
// freshness without it. Keep this boundary distinct from a failed recovery.
func (w *World) DisasterRecovery(ctx context.Context, mode string, cold bool) error {
	switch mode {
	case "witness", "all-stale", "compacted", "compacted-no-record", "compacted-old-data":
	default:
		return fmt.Errorf("unknown disaster recovery mode %q", mode)
	}
	a := w.Devices[0].App
	if err := a.CreateEnvironment(ctx, "staging"); err != nil {
		return err
	}
	if err := w.Share(0); err != nil {
		return err
	}
	w.Model["staging"] = map[string]string{}
	oldModels := make(map[string]map[string]string)
	for _, env := range []string{"default", "staging"} {
		old := maps.Clone(w.Model[env])
		old["A"], old["B"] = env+"-old-a", env+"-old-b"
		if _, err := a.ImportVariables(ctx, app.Env(env), old, true); err != nil {
			return err
		}
		w.Model[env] = old
		oldModels[env] = maps.Clone(old)
		if err := w.Check(ctx, env); err != nil {
			return err
		}
	}
	oldDevices := make([]recoveryDevice, len(w.Devices))
	for i, d := range w.Devices {
		selection := "default"
		if i%2 == 1 {
			selection = "staging"
		}
		if err := d.App.SwitchEnvironment(ctx, selection); err != nil {
			return err
		}
		backup, err := backupRecoveryDevice(d)
		if err != nil {
			return err
		}
		oldDevices[i] = backup
	}
	oldStore, err := w.backupRecoveryStore(ctx)
	if err != nil {
		return err
	}
	for _, env := range []string{"default", "staging"} {
		latest := maps.Clone(w.Model[env])
		latest["A"], latest["B"] = env+"-latest-a", env+"-latest-b"
		if _, err := w.Devices[1].App.ImportVariables(ctx, app.Env(env), latest, true); err != nil {
			return err
		}
		w.Model[env] = latest
	}
	if err := a.SetRole(ctx, w.Devices[1].ID, "admin", "", true); err != nil {
		return err
	}
	for _, env := range []string{"default", "staging"} {
		if err := w.Check(ctx, env); err != nil {
			return err
		}
	}
	compacted := mode == "compacted" || mode == "compacted-no-record" || mode == "compacted-old-data"
	if compacted {
		for _, env := range []string{"default", "staging"} {
			result, err := a.CompactHistory(ctx, env, 1)
			if err != nil {
				return err
			}
			if result == nil || result.Removed == 0 || result.Kept != 1 {
				return fmt.Errorf("recovery fixture did not actually compact %s: %+v", env, result)
			}
			// The next compaction deletes what this one listed.
			if result, err = a.CompactHistory(ctx, env, 1); err != nil {
				return err
			}
			if result.Deleted == 0 {
				return fmt.Errorf("recovery fixture did not delete what it compacted in %s: %+v", env, result)
			}
			cfg, err := config.LoadProjectFrom(a.RepositoryDir)
			if err != nil {
				return err
			}
			if err := withEnvironments(ctx, a, cfg); err != nil {
				return err
			}
			scope := storage.StateScope(cfg.WorkspaceID, cfg.Resource(env))
			for _, kind := range []storage.Kind{storage.KindState, storage.KindCompaction} {
				refs, err := w.Devices[0].Store.Discover(ctx, kind, scope)
				if err != nil {
					return err
				}
				if len(refs) != 1 {
					return fmt.Errorf("compacted recovery %s/%s has %d objects, want one", env, kind, len(refs))
				}
			}
		}
	}
	currentDevices := make([]recoveryDevice, len(w.Devices))
	for i, d := range w.Devices {
		if err := d.App.SwitchEnvironment(ctx, "default"); err != nil {
			return err
		}
		backup, err := backupRecoveryDevice(d)
		if err != nil {
			return err
		}
		currentDevices[i] = backup
	}
	currentStore, err := w.backupRecoveryStore(ctx)
	if err != nil {
		return err
	}
	for i := range w.Devices {
		backup := oldDevices[i]
		if mode == "compacted-old-data" || mode == "witness" && i == 0 {
			backup = currentDevices[i]
		}
		if err := w.restoreRecoveryDevice(i, backup, cold); err != nil {
			return err
		}
	}
	if !compacted {
		if err := w.restoreRecoveryStore(ctx, oldStore); err != nil {
			return err
		}
	}
	if mode == "compacted-old-data" {
		// The restored store keeps the latest signed Control and compaction logs,
		// but its ciphertext and State DAG come from an older backup. The current
		// trusted checkpoints must still reject this mixture: a compaction
		// can excuse missing ancestors only while its retained floor is present.
		var mixed []storage.Object
		for _, object := range currentStore {
			if object.Kind != storage.KindState {
				mixed = append(mixed, object)
			}
		}
		for _, object := range oldStore {
			if object.Kind == storage.KindState {
				mixed = append(mixed, object)
			}
		}
		if err := w.restoreRecoveryStore(ctx, mixed); err != nil {
			return err
		}
	}
	if mode == "compacted-no-record" {
		records := 0
		for _, object := range currentStore {
			if object.Kind == storage.KindCompaction {
				if err := w.Devices[0].Store.Delete(ctx, object.Kind, object.Scope, object.Rev); err != nil {
					return err
				}
				records++
			}
		}
		if records != 2 {
			return fmt.Errorf("expected one compaction record per environment, got %d", records)
		}
	}
	for i, d := range w.Devices {
		selection := "default"
		if i%2 == 1 && mode != "compacted-old-data" {
			selection = "staging"
		}
		// The choice is local; whether it still exists needs storage, which
		// the restore may have rolled back.
		cfg, err := config.LoadProjectFrom(d.App.RepositoryDir)
		if err != nil {
			return err
		}
		local, err := config.LoadLocalStateFrom(d.App.LocalStateDir(), cfg.WorkspaceID)
		if current := local.Current; err != nil || current != selection && (current != "" || selection != "default") {
			return fmt.Errorf("backup restore mixed personal selection for device %d: got %q want %q: %v", i, current, selection, err)
		}
		for _, env := range []string{"default", "staging"} {
			start := len(w.Tape.Recording.Entries)
			got, err := d.App.ListVariables(ctx, env, "")
			if mode == "compacted-no-record" || mode == "compacted-old-data" || mode == "witness" && i == 0 {
				if err := requireCode(err, apperr.CodeRollback); err != nil {
					return fmt.Errorf("retained witness accepted a rolled-back store: %w", err)
				}
				if got != nil {
					return fmt.Errorf("rollback rejection exposed partial secrets")
				}
				if err := requireCode(d.App.AddVariable(ctx, app.Env(env), "", "MUST_NOT_WRITE", "recovery-canary"), apperr.CodeRollback); err != nil {
					return err
				}
			} else {
				want := w.Model[env]
				if !compacted {
					want = oldModels[env]
				}
				if err != nil || !reflect.DeepEqual(got, want) {
					return fmt.Errorf("restored reader %d/%s returned an unexpected snapshot: %v", i, env, err)
				}
			}
			if err := requireReadOnlyStorage(w.Tape.Recording.Entries[start:]); err != nil {
				return err
			}
		}
	}
	if err := w.restoreRecoveryStore(ctx, currentStore); err != nil {
		return err
	}
	for _, env := range []string{"default", "staging"} {
		if err := w.Check(ctx, env); err != nil {
			return err
		}
		if err := w.Devices[len(w.Devices)-1].App.AddVariable(ctx, app.Env(env), "", "RECOVERED", "acknowledged-after-recovery"); err != nil {
			return err
		}
		w.Model[env]["RECOVERED"] = "acknowledged-after-recovery"
		if err := w.Check(ctx, env); err != nil {
			return err
		}
	}
	return nil
}
