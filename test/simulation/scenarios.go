package simulation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

var Scenarios = []string{"disaster-witness-warm", "disaster-witness-cold", "disaster-all-stale-warm", "disaster-all-stale-cold", "disaster-compacted-warm", "disaster-compacted-cold", "disaster-compacted-no-record-warm", "disaster-compacted-no-record-cold", "disaster-compacted-old-data-warm", "disaster-compacted-old-data-cold", "portable-config", "output-boundary-public", "output-boundary-hardlink", "output-boundary-canceled-hardlink", "output-boundary-removed-hardlink", "wire-format-warm", "wire-format-cold", "contention-add-exhausted", "contention-add-yield", "contention-edit-exhausted", "contention-edit-yield", "contention-delete-exhausted", "contention-delete-yield", "contention-import-exhausted", "contention-import-yield", "contention-sync-exhausted", "contention-sync-yield", "environments", "history", "membership", "concurrent-keys", "conflicting-edits", "control-fork", "trust-root", "write-faults", "read-faults", "file-output", "public-surface", "local-corruption", "adversarial-storage", "delete-faults", "partition-recovery", "stale-writer", "concurrent-environments", "concurrent-faults", "forged-state-signature", "team-incident", "team-migration", "locked-device", "rejected-edits", "request-signature-attack", "refounding", "first-member", "secret-formats", "same-user-processes", "lost-device-replacement", "multiple-workspaces", "shared-storage-workspaces", "metadata-control-count", "metadata-state-count", "metadata-compaction-count", "metadata-control-duplicate", "metadata-state-duplicate", "request-flood", "hidden-request-conflict", "partial-key-lost", "access-policy"}

func requireCode(e error, c apperr.Code) error {
	if ErrorCode(e) != string(c) {
		return fmt.Errorf("got %s want %s: %v", ErrorCode(e), c, e)
	}
	return nil
}
func (w *World) Scenario(ctx context.Context, name string) error {
	ctx = wsp.WithSerialHeadReads(ctx)
	a, b := w.Devices[0].App, w.Devices[1].App
	// Every scenario starts with a real acknowledged revision.
	if e := a.AddSecret(ctx, app.Env("default"), "BASE", "original"); e != nil {
		return e
	}
	w.Model["default"]["BASE"] = "original"
	if name == "access-policy" {
		return w.AccessPolicy(ctx)
	}
	if strings.HasPrefix(name, "retained-observer-") {
		cache := strings.TrimPrefix(name, "retained-observer-")
		if cache != "warm" && cache != "cold" {
			return fmt.Errorf("invalid retained observer scenario %q", name)
		}
		return w.RetainedObserver(ctx, cache == "cold")
	}
	if name == "observer-control-cold" || name == "observer-control-warm" {
		return w.ObserverControlEquivocation(ctx, name == "observer-control-cold")
	}
	if strings.HasPrefix(name, "observer-state-") {
		parts := strings.Split(strings.TrimPrefix(name, "observer-state-"), "-")
		if len(parts) != 2 || parts[0] != "conflict" && parts[0] != "disjoint" || parts[1] != "warm" && parts[1] != "cold" {
			return fmt.Errorf("invalid observer state scenario %q", name)
		}
		return w.ObserverStateEquivocation(ctx, parts[0] == "conflict", parts[1] == "cold")
	}
	if strings.HasPrefix(name, "history-snapshot-") {
		parts := strings.Split(strings.TrimPrefix(name, "history-snapshot-"), "-")
		if len(parts) != 3 || parts[2] != "warm" && parts[2] != "cold" {
			return fmt.Errorf("invalid history snapshot scenario %q", name)
		}
		return w.HistorySnapshot(ctx, parts[0], parts[1], parts[2] == "cold")
	}
	if strings.HasPrefix(name, "disaster-") {
		mode := strings.TrimPrefix(name, "disaster-")
		cold := strings.HasSuffix(mode, "-cold")
		mode = strings.TrimSuffix(strings.TrimSuffix(mode, "-cold"), "-warm")
		return w.DisasterRecovery(ctx, mode, cold)
	}
	if strings.HasPrefix(name, "metadata-") {
		return w.MetadataFlood(ctx, strings.TrimPrefix(name, "metadata-"))
	}
	if strings.HasPrefix(name, "contention-") {
		return w.Contention(ctx, strings.TrimPrefix(name, "contention-"))
	}
	if strings.HasPrefix(name, "output-boundary-") {
		return w.OutputBoundary(ctx, strings.TrimPrefix(name, "output-boundary-"))
	}
	if strings.HasPrefix(name, "wire-format-") {
		return w.WireAttacks(ctx, name == "wire-format-cold")
	}
	if strings.HasPrefix(name, "partial-key-") {
		return w.PartialKeys(ctx, strings.TrimPrefix(name, "partial-key-"))
	}
	switch name {
	case "portable-config":
		return w.PortableConfig(ctx)
	case "hidden-request-conflict":
		return w.HiddenRequestConflict(ctx)
	case "request-flood":
		return w.RequestFlood(ctx)
	case "multiple-workspaces":
		return w.MultipleWorkspaces(ctx, false)
	case "shared-storage-workspaces":
		return w.MultipleWorkspaces(ctx, true)
	case "lost-device-replacement":
		return w.DeviceReplacement(ctx)
	case "same-user-processes":
		return w.LocalProcesses(ctx)
	case "secret-formats":
		return w.SecretFormats(ctx)
	case "refounding":
		return w.Refounding(ctx)
	case "request-signature-attack":
		return w.RequestSignatureAttack(ctx)
	case "rejected-edits":
		return w.RejectedEdits(ctx)
	case "locked-device":
		return w.LockedDevice(ctx)
	case "team-migration":
		return w.TeamMigration(ctx)
	case "team-incident":
		return w.TeamIncident(ctx)
	case "forged-state-signature":
		return w.StateSignatureAttack(ctx)
	case "environments":
		if e := a.CreateEnvironment(ctx, "staging"); e != nil {
			return e
		}
		w.Model["staging"] = map[string]string{}
		if e := w.Share(0); e != nil {
			return e
		}
		if current, e := b.CurrentEnvironment(ctx); e != nil || current != "default" {
			return fmt.Errorf("personal environment leaked: %s %v", current, e)
		}
		if e := a.AddSecret(ctx, app.Env("staging"), "ONLY", "staging"); e != nil {
			return e
		}
		w.Model["staging"]["ONLY"] = "staging"
		if e := w.Check(ctx, "staging"); e != nil {
			return e
		}
		if e := w.Check(ctx, "default"); e != nil {
			return e
		}
		if e := a.RenameEnvironment(ctx, "staging", "renamed"); e != nil {
			return e
		}
		w.Model["renamed"] = w.Model["staging"]
		delete(w.Model, "staging")
		if e := w.Share(0); e != nil {
			return e
		}
		if e := w.Check(ctx, "renamed"); e != nil {
			return e
		}
		if e := a.SwitchEnvironment(ctx, "default"); e != nil {
			return e
		}
		if previous, e := a.SwitchPrevious(ctx); e != nil || previous != "renamed" {
			return fmt.Errorf("previous: %s %v", previous, e)
		}
		if e := a.SwitchEnvironment(ctx, "default"); e != nil {
			return e
		}
		inc, e := environmentResource(ctx, a, "renamed")
		if e != nil {
			return e
		}
		inc = strings.TrimPrefix(inc, config.ResourcePrefix)
		if _, e := a.DeleteEnvironment(ctx, "renamed", false); e != nil {
			return e
		}
		delete(w.Model, "renamed")
		if e := a.CreateEnvironment(ctx, "renamed"); e != nil {
			return e
		}
		w.Model["renamed"] = map[string]string{}
		recreated, e := environmentResource(ctx, a, "renamed")
		if e != nil {
			return e
		}
		if recreated == config.ResourcePrefix+inc {
			return fmt.Errorf("recreated environment reused incarnation")
		}
		if e := w.Share(0); e != nil {
			return e
		}
		if e := w.Check(ctx, "renamed"); e != nil {
			return e
		}
		if _, e := a.PurgeIncarnation(ctx, inc); e != nil {
			return e
		}
		if e := a.SwitchEnvironment(ctx, "default"); e != nil {
			return e
		}
		if _, e := a.DeleteEnvironment(ctx, "renamed", true); e != nil {
			return e
		}
		delete(w.Model, "renamed")
		return w.Share(0)
	case "history":
		before := clone(w.Model["default"])
		if e := a.EditSecret(ctx, app.Env("default"), "BASE", "changed"); e != nil {
			return e
		}
		w.Model["default"]["BASE"] = "changed"
		history, e := a.ListHistory(ctx, "default")
		if e != nil {
			return e
		}
		if len(history) != 2 {
			return fmt.Errorf("history length %d want 2", len(history))
		}
		diff, e := a.DiffHistory(ctx, "default", 1, 2)
		if e != nil {
			return e
		}
		if !reflect.DeepEqual(diff.Modified, []string{"BASE"}) {
			return fmt.Errorf("wrong diff: %+v", diff)
		}
		snapshot, e := a.ReadWorkspace(ctx)
		if e != nil {
			return e
		}
		for _, env := range snapshot.Environments {
			if env.Name == "default" {
				target := app.EnvironmentTarget{WorkspaceID: snapshot.WorkspaceID, Environment: env.Name, Incarnation: env.Incarnation}
				if e := a.RestoreHistoryRevision(ctx, target, history[0].Tag); e != nil {
					return e
				}
			}
		}
		w.Model["default"] = before
		if e := w.Check(ctx, "default"); e != nil {
			return e
		}
		result, e := a.CompactHistory(ctx, "default", 1)
		if e != nil {
			return e
		}
		if result.Removed == 0 {
			return fmt.Errorf("compaction removed nothing")
		}
		for i := range w.Devices {
			w.Restart(i)
		}
		return w.Check(ctx, "default")
	case "membership":
		if e := requireCode(b.SetRole(ctx, w.Devices[0].ID, "admin", "", false), apperr.CodeAccessDenied); e != nil {
			return e
		}
		if e := requireCode(b.RemoveMember(ctx, w.Devices[0].ID), apperr.CodeAccessDenied); e != nil {
			return e
		}
		if e := a.SetRole(ctx, w.Devices[1].ID, "admin", "", true); e != nil {
			return e
		}
		if e := b.SetRole(ctx, w.Devices[1].ID, "admin", "", false); e != nil {
			return e
		}
		if e := a.RemoveMember(ctx, w.Devices[1].ID); e != nil {
			return e
		}
		// Authorization rejection alone is insufficient: the removed key must
		// also fail to open the newest key directly from storage, so nothing
		// written from now on reaches it.
		cfg, err := config.LoadProjectFrom(a.RepositoryDir)
		if err != nil {
			return err
		}
		view, err := wsp.LoadControl(ctx, w.Devices[0].Store, cfg.WorkspaceID, digest.Digest(cfg.ControlGenesis), nil)
		if err != nil {
			return err
		}
		id, err := w.Devices[1].Keys.Load(cfg.WorkspaceID)
		if err != nil {
			return err
		}
		defer func() { _ = id.Close() }()
		if err := requireKeyHeadsClosed(ctx, w.Devices[0].Store, view, cfg.WorkspaceID, cfg.Resource("default"), id.Identity); err != nil {
			return err
		}
		if e := a.AddSecret(ctx, app.Env("default"), "AFTER_REMOVAL", "value"); e != nil {
			return e
		}
		w.Model["default"]["AFTER_REMOVAL"] = "value"
		states, err := wsp.LoadStates(ctx, w.Devices[0].Store, view, cfg.WorkspaceID, cfg.Resource("default"))
		if err != nil {
			return err
		}
		for _, head := range states.Heads {
			_, err := decryptWith(ctx, w.Devices[0].Store, view, head, id.Identity)
			var noMatch *agecrypto.NoIdentityMatchError
			if !errors.As(err, &noMatch) {
				return fmt.Errorf("removed key could decrypt a value written after the removal: %v", err)
			}
		}

		if _, e := b.ListSecrets(ctx, "default"); requireCode(e, apperr.CodeNotMember) != nil {
			return fmt.Errorf("removed device read: %v", e)
		}
		if e := requireCode(b.AddSecret(ctx, app.Env("default"), "UNAUTHORIZED", "value"), apperr.CodeNotMember); e != nil {
			return e
		}
		r, e := b.InitializeRepository(ctx, app.InitOptions{})
		if e != nil {
			return e
		}
		if !r.Pending {
			return fmt.Errorf("removed device silently rejoined")
		}
		requests, e := a.ListJoinRequests(ctx)
		if e != nil {
			return e
		}
		if len(requests) != 1 {
			return fmt.Errorf("pending requests %d", len(requests))
		}
		if e := a.ApproveMember(ctx, w.Devices[1].ID, ""); e != nil {
			return e
		}
		members, e := a.ListMembers(ctx)
		if e != nil {
			return e
		}
		if len(members) != len(w.Devices) {
			return fmt.Errorf("membership count changed")
		}
		return w.Check(ctx, "default")
	case "concurrent-keys":
		var ops []func(int) error
		for range w.Devices {
			ops = append(ops, func(i int) error {
				return w.Devices[i].App.AddSecret(ctx, app.Env("default"), fmt.Sprintf("FROM_%d", i), "kept")
			})
		}
		if e := w.Batch(ctx, "publish", ops); e != nil {
			return e
		}
		for i := range w.Devices {
			w.Model["default"][fmt.Sprintf("FROM_%d", i)] = "kept"
		}
		if e := w.Check(ctx, "default"); e != nil {
			return e
		}
		if e := a.SyncSecrets(ctx, "default"); e != nil {
			return e
		}
		return w.Check(ctx, "default")
	case "conflicting-edits":
		if e := w.Batch(ctx, "publish", []func(int) error{func(int) error { return a.EditSecret(ctx, app.Env("default"), "BASE", "alice") }, func(int) error { return b.EditSecret(ctx, app.Env("default"), "BASE", "bob") }}); e != nil {
			return e
		}
		set, e := a.ListConflicts(ctx, "default")
		if e != nil {
			return e
		}
		if len(set.Conflicts) != 1 || set.Conflicts[0].Key != "BASE" {
			return fmt.Errorf("concurrent edits not reported: %+v", set)
		}
		if _, e := a.ListSecrets(ctx, "default"); requireCode(e, apperr.CodeSecretConflict) != nil {
			return fmt.Errorf("conflicted read accepted: %v", e)
		}
		if e := requireCode(a.ResolveSecrets(ctx, "default", []string{"obsolete"}, []app.SecretChoice{{Key: "BASE", Value: "lost"}}), apperr.CodeConflict); e != nil {
			return e
		}
		if e := a.ResolveSecrets(ctx, "default", set.Heads, []app.SecretChoice{{Key: "BASE", Value: "resolved"}}); e != nil {
			return e
		}
		w.Model["default"]["BASE"] = "resolved"
		return w.Check(ctx, "default")
	case "control-fork":
		if len(w.Devices) < 3 {
			return fmt.Errorf("control fork needs three devices")
		}
		if e := a.SetRole(ctx, w.Devices[1].ID, "admin", "", true); e != nil {
			return e
		}
		if e := w.Batch(ctx, "publish", []func(int) error{func(int) error { return allowFork(a.SetRole(ctx, w.Devices[2].ID, "admin", "", true)) }, func(int) error { return allowFork(b.SetRole(ctx, w.Devices[1].ID, "admin", "", false)) }}); e != nil {
			return e
		}
		// a is an admin of both heads, so a change of a's that forked joins
		// the heads at once when the join keeps it; otherwise everyone else
		// sees the fork until a's next operation joins them.
		if _, e := w.Devices[2].App.ListSecrets(ctx, "default"); e != nil && requireCode(e, apperr.CodeControlForked) != nil {
			return fmt.Errorf("forked read: %v", e)
		}
		if _, e := a.ListSecrets(ctx, "default"); e != nil {
			return e
		}
		return w.Check(ctx, "default")
	case "trust-root":
		c, e := config.LoadProjectFrom(a.RepositoryDir)
		if e != nil {
			return e
		}
		trusted := c.ControlGenesis
		c.ControlGenesis = "sha256:" + strings.Repeat("0", 64)
		if e := config.SaveProjectTo(a.RepositoryDir, c); e != nil {
			return e
		}
		for _, op := range []func() error{func() error { _, e := a.ListSecrets(ctx, "default"); return e }, func() error { return a.AddSecret(ctx, app.Env("default"), "EVIL", "x") }, func() error { _, e := a.ListMembers(ctx); return e }} {
			if e := requireCode(op(), apperr.CodeTrustRootChanged); e != nil {
				return e
			}
		}
		c.ControlGenesis = trusted
		if e := config.SaveProjectTo(a.RepositoryDir, c); e != nil {
			return e
		}
		return w.Check(ctx, "default")
	case "write-faults":
		for _, mode := range []string{"before", "after", "cancel"} {
			key := "FAULT_" + mode
			w.Devices[0].Store.Arm(Fault{"publish", 1, mode})
			e := a.AddSecret(ctx, app.Env("default"), key, "durable")
			if e == nil {
				return fmt.Errorf("%s publish failure not delivered", mode)
			}
			w.Devices[0].Store.Arm(Fault{})
			if mode == "after" {
				w.Model["default"][key] = "durable"
			}
			if e := w.Check(ctx, "default"); e != nil {
				return e
			}
			if mode != "after" {
				if e := a.AddSecret(ctx, app.Env("default"), key, "durable"); e != nil {
					return e
				}
				w.Model["default"][key] = "durable"
			}
		}
		return w.Check(ctx, "default")
	case "read-faults":
		for _, f := range []Fault{{"head", 1, "before"}, {"head", 1, "corrupt"}, {"head", 1, "missing"}, {"blob", 1, "short"}, {"blob", 1, "corrupt"}, {"blob", 1, "missing"}, {"discover", 1, "before"}, {"discover", 1, "stale"}} {
			if e := os.RemoveAll(a.CacheDir); e != nil {
				return e
			}
			w.Devices[0].Store.Arm(f)
			got, e := a.ListSecrets(ctx, "default")
			if e == nil && !reflect.DeepEqual(got, w.Model["default"]) {
				return fmt.Errorf("read fault exposed incorrect state: %+v", f)
			}
			if w.Devices[0].Store.calls[f.Method] < f.At {
				return fmt.Errorf("fault not reached: %+v", f)
			}
			w.Devices[0].Store.Arm(Fault{})
			w.Restart(0)
			a = w.Devices[0].App
			if e := w.Check(ctx, "default"); e != nil {
				return e
			}
		}
		return nil
	case "file-output":
		if e := a.PullSecretsToFile(ctx, "default"); e != nil {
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
		kept, e := a.PullSecretsToFileWith(ctx, "default", false)
		if e != nil {
			return e
		}
		if got, _ := os.ReadFile(path); string(got) != "invalid dotenv !!!" || len(kept.Files.Blocked) != 1 {
			return fmt.Errorf("pull replaced a file changed here: %+v", kept.Files)
		}
		if _, e := a.PullSecretsToFileWith(ctx, "default", true); e != nil {
			return e
		}
		data, _, count, pe := a.PullSecrets(ctx, "default")
		if pe != nil || count != len(w.Model["default"]) || !strings.Contains(string(data), "BASE=") {
			return fmt.Errorf("pull bytes: count %d error %v", count, pe)
		}
		return w.fileLifecycle(ctx)
	case "public-surface":
		migrationApp := *a
		migrationApp.StorageURL = ""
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
		a.SetRepositoryDir(a.RepositoryDir)
		if _, e := a.WorkspaceID(); e != nil {
			return e
		}
		if got, e := a.DefaultStorageURL(); e != nil || got != "oci://ghcr.io/team/workspace-enbu" {
			return fmt.Errorf("default storage: %s %v", got, e)
		}
		if _, _, e := a.CreateIdentity(); e != nil {
			return e
		}
		if _, e := a.IdentityInfo(); e != nil {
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
		if _, e := a.IdentityInfo(); e != nil {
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
		if _, e := a.ImportSecrets(ctx, app.Env("default"), map[string]string{"BASE": "overwrite"}, false); requireCode(e, apperr.CodeSecretExists) != nil {
			return fmt.Errorf("import conflict: %v", e)
		}
		target := app.EnvironmentTarget{WorkspaceID: cfg.WorkspaceID, Environment: "default", Incarnation: strings.TrimPrefix(defaultResource, config.ResourcePrefix)}
		if _, e := a.ImportSecrets(ctx, target, map[string]string{"BASE": "overwrite"}, false); requireCode(e, apperr.CodeSecretExists) != nil {
			return fmt.Errorf("screen import conflict: %v", e)
		}
		// A change from a screen of an environment since re-created writes nothing.
		stale := target
		stale.Incarnation = "replaced"
		if e := requireCode(a.AddSecret(ctx, stale, "STALE", "x"), apperr.CodeConflict); e != nil {
			return e
		}
		if e := requireCode(a.EditSecret(ctx, stale, "BASE", "x"), apperr.CodeConflict); e != nil {
			return e
		}
		if e := requireCode(a.DeleteSecret(ctx, stale, "BASE"), apperr.CodeConflict); e != nil {
			return e
		}
		if e := a.AddSecret(ctx, target, "SHOWN", "1"); e != nil {
			return e
		}
		if e := a.EditSecret(ctx, target, "SHOWN", "2"); e != nil {
			return e
		}
		if e := a.DeleteSecret(ctx, target, "SHOWN"); e != nil {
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
	case "local-corruption":
		// Personal state corruption must not silently select the team default.
		id, e := a.WorkspaceID()
		if e != nil {
			return e
		}
		if e := config.SaveLocalStateTo(a.Runtime.LocalStateDir, id, &config.LocalConfig{}); e != nil {
			return e
		}
		files, e := filepath.Glob(filepath.Join(a.Runtime.LocalStateDir, "state", "*"))
		if e != nil || len(files) != 1 {
			return fmt.Errorf("state file missing: %v", e)
		}
		data, e := os.ReadFile(files[0])
		if e != nil {
			return e
		}
		if e := os.WriteFile(files[0], []byte("[malformed"), 0600); e != nil {
			return e
		}
		if _, e := a.CurrentEnvironment(ctx); e == nil {
			return fmt.Errorf("corrupt personal state silently accepted")
		}
		if e := os.WriteFile(files[0], data, 0600); e != nil {
			return e
		}
		// A corrupt optimization cache must be discarded and rebuilt.
		_ = filepath.WalkDir(a.CacheDir, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				return os.WriteFile(path, []byte("damaged"), 0600)
			}
			return err
		})
		w.Restart(0)
		return w.Check(ctx, "default")
	case "adversarial-storage":
		c, e := config.LoadProjectFrom(a.RepositoryDir)
		if e != nil {
			return e
		}
		scope := storage.StateScope(c.WorkspaceID, c.Resource("default"))
		// Digest-valid objects with invalid signatures or encoding carry no authority.
		for _, kind := range []storage.Kind{storage.KindState, storage.KindControl, storage.KindRequest} {
			sc := ""
			if kind == storage.KindState {
				sc = scope
			}
			o := storagetest.Object(kind, sc, "forged signed object", "forged ciphertext")
			if e := w.Devices[0].Store.Publish(ctx, o); e != nil {
				return e
			}
		}
		if e := w.Check(ctx, "default"); e != nil {
			return e
		}
		requests, e := a.ListJoinRequests(ctx)
		if e != nil {
			return e
		}
		if len(requests) != 0 {
			return fmt.Errorf("forged request gained authority")
		}
		// Removing an acknowledged current state must fail closed on every device.
		revs, e := w.Devices[0].Store.Discover(ctx, storage.KindState, scope)
		if e != nil {
			return e
		}
		var saved []storage.Object
		for _, rev := range revs {
			head, e := w.Devices[0].Store.FetchHead(ctx, storage.KindState, scope, rev)
			if e != nil {
				return e
			}
			blob, e := storage.ReadPayload(ctx, w.Devices[0].Store, storage.KindState, scope, rev, storage.MaxPayloadBytes)
			if e != nil {
				return e
			}
			saved = append(saved, storage.Object{Kind: storage.KindState, Scope: scope, Rev: rev, Head: head, Payload: blob})
			if e := w.Devices[0].Store.Delete(ctx, storage.KindState, scope, rev); e != nil {
				return e
			}
		}
		for _, d := range w.Devices {
			if _, e := d.App.ListSecrets(ctx, "default"); requireCode(e, apperr.CodeRollback) != nil {
				return fmt.Errorf("rollback accepted: %v", e)
			}
		}
		for _, o := range saved {
			if e := w.Devices[0].Store.Publish(ctx, o); e != nil {
				return e
			}
		}
		return w.Check(ctx, "default")
	case "delete-faults":
		for _, mode := range []string{"before", "after"} {
			if e := a.EditSecret(ctx, app.Env("default"), "BASE", mode); e != nil {
				return e
			}
			w.Model["default"]["BASE"] = mode
			w.Devices[0].Store.Arm(Fault{"delete", 1, mode})
			if _, e := a.CompactHistory(ctx, "default", 1); e == nil {
				return fmt.Errorf("delete failure not delivered")
			}
			w.Devices[0].Store.Arm(Fault{})
			if e := w.Check(ctx, "default"); e != nil {
				return e
			}
			if _, e := a.CompactHistory(ctx, "default", 1); e != nil {
				return e
			}
		}
		return w.Check(ctx, "default")

	case "partition-recovery":
		w.Devices[1].Store.Arm(Fault{"*", 0, "partition"})
		if e := b.AddSecret(ctx, app.Env("default"), "OFFLINE", "lost"); e == nil {
			return fmt.Errorf("partitioned write acknowledged")
		}
		if e := a.AddSecret(ctx, app.Env("default"), "ONLINE", "kept"); e != nil {
			return e
		}
		w.Model["default"]["ONLINE"] = "kept"
		w.Devices[1].Store.Arm(Fault{})
		w.Restart(1)
		if e := w.Devices[1].App.SyncSecrets(ctx, "default"); e != nil {
			return e
		}
		return w.Check(ctx, "default")
	case "stale-writer":
		if e := w.Check(ctx, "default"); e != nil {
			return e
		}
		if e := a.AddSecret(ctx, app.Env("default"), "FROM_A", "kept"); e != nil {
			return e
		}
		w.Model["default"]["FROM_A"] = "kept"
		w.Devices[1].Store.Arm(Fault{"discover", 0, "stale"})
		if e := b.AddSecret(ctx, app.Env("default"), "FROM_B", "kept"); e != nil {
			return e
		}
		w.Model["default"]["FROM_B"] = "kept"
		w.Devices[1].Store.Arm(Fault{})
		if e := a.SyncSecrets(ctx, "default"); e != nil {
			return e
		}
		return w.Check(ctx, "default")

	case "concurrent-environments":
		if e := a.CreateEnvironment(ctx, "alpha"); e != nil {
			return e
		}
		if e := b.CreateEnvironment(ctx, "beta"); e != nil {
			return e
		}
		if e := a.AddSecret(ctx, app.Env("alpha"), "ALPHA", "a"); e != nil {
			return e
		}
		if e := b.AddSecret(ctx, app.Env("beta"), "BETA", "b"); e != nil {
			return e
		}
		// A member update must include environments another member created.
		if e := a.RemoveMember(ctx, w.Devices[1].ID); e != nil {
			return e
		}
		if _, e := b.InitializeRepository(ctx, app.InitOptions{}); e != nil {
			return e
		}
		if e := a.ApproveMember(ctx, w.Devices[1].ID, ""); e != nil {
			return e
		}
		snapshot, e := a.ReadWorkspace(ctx)
		if e != nil {
			return e
		}
		if snapshot.Environment != "alpha" || snapshot.Secrets["ALPHA"] != "a" || len(snapshot.Environments) != 3 {
			return fmt.Errorf("workspace snapshot mixed the active environment and its secrets")
		}
		w.Model["alpha"] = map[string]string{"ALPHA": "a"}
		w.Model["beta"] = map[string]string{"BETA": "b"}
		if e := w.Check(ctx, "alpha"); e != nil {
			return e
		}
		if e := w.Check(ctx, "beta"); e != nil {
			return e
		}
		return w.Check(ctx, "default")

	case "concurrent-faults":
		for index, mode := range []string{"before", "after", "crash-before", "crash-after"} {
			left, right := fmt.Sprintf("LEFT_%d", index), fmt.Sprintf("RIGHT_%d", index)
			w.Devices[0].Store.Arm(Fault{"publish", 1, mode})
			results, e := w.runBatch(ctx, "publish", []func(int) error{func(int) error { return a.AddSecret(ctx, app.Env("default"), left, "a") }, func(int) error { return b.AddSecret(ctx, app.Env("default"), right, "b") }})
			if e != nil {
				return e
			}
			if results[0] == nil || results[1] != nil {
				return fmt.Errorf("concurrent fault %s: %v", mode, results)
			}
			w.Devices[0].Store.Arm(Fault{})
			if errors.Is(results[0], ErrCrash) {
				w.Restart(0)
				a = w.Devices[0].App
			}
			w.Model["default"][right] = "b"
			if mode == "after" || mode == "crash-after" {
				w.Model["default"][left] = "a"
			}
			if e := w.Check(ctx, "default"); e != nil {
				return e
			}
			if _, ok := w.Model["default"][left]; !ok {
				if e := a.AddSecret(ctx, app.Env("default"), left, "a"); e != nil {
					return e
				}
				w.Model["default"][left] = "a"
			}
			if e := a.SyncSecrets(ctx, "default"); e != nil {
				return e
			}
			if e := w.Check(ctx, "default"); e != nil {
				return e
			}
		}
		return nil

	default:
		return fmt.Errorf("unknown scenario %q", name)
	}
}

func allowFork(e error) error {
	if ErrorCode(e) == string(apperr.CodeControlForked) {
		return nil
	}
	return e
}
