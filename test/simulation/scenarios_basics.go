package simulation

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

func (w *World) scenarioEnvironments(ctx context.Context, a, b *app.App) error {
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
	if e := a.AddVariable(ctx, app.Env("staging"), "", "ONLY", "staging"); e != nil {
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
	inc = strings.TrimPrefix(inc, environment.ResourcePrefix)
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
	if recreated == environment.ResourcePrefix+inc {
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
}

func (w *World) scenarioHistory(ctx context.Context, a, b *app.App) error {
	before := clone(w.Model["default"])
	if e := a.EditVariable(ctx, app.Env("default"), "", "BASE", "changed"); e != nil {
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
}

func (w *World) scenarioMembership(ctx context.Context, a, b *app.App) error {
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
	id, err := w.Devices[1].Keys.Load(ctx, cfg.WorkspaceID)
	if err != nil {
		return err
	}
	defer func() { _ = id.Close() }()
	if err := requireKeyHeadsClosed(ctx, w.Devices[0].Store, view, cfg.WorkspaceID, cfg.Resource("default"), id.Identity); err != nil {
		return err
	}
	if e := a.AddVariable(ctx, app.Env("default"), "", "AFTER_REMOVAL", "value"); e != nil {
		return e
	}
	w.Model["default"]["AFTER_REMOVAL"] = "value"
	states, err := wsp.LoadStates(ctx, w.Devices[0].Store, view, cfg.WorkspaceID, cfg.Resource("default"))
	if err != nil {
		return err
	}
	for _, head := range states.Heads {
		_, err := decryptWith(ctx, w.Devices[0].Store, view, head, id.Identity)
		if _, ok := errors.AsType[*agecrypto.NoIdentityMatchError](err); !ok {
			return fmt.Errorf("removed key could decrypt a value written after the removal: %v", err)
		}
	}

	if _, e := b.ListVariables(ctx, "default", ""); requireCode(e, apperr.CodeNotMember) != nil {
		return fmt.Errorf("removed device read: %v", e)
	}
	if e := requireCode(b.AddVariable(ctx, app.Env("default"), "", "UNAUTHORIZED", "value"), apperr.CodeNotMember); e != nil {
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
}

func (w *World) scenarioConcurrentKeys(ctx context.Context, a, b *app.App) error {
	var ops []func(int) error
	for range w.Devices {
		ops = append(ops, func(i int) error {
			return w.Devices[i].App.AddVariable(ctx, app.Env("default"), "", fmt.Sprintf("FROM_%d", i), "kept")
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
	if e := app.SyncEnvironment(ctx, a, "default"); e != nil {
		return e
	}
	return w.Check(ctx, "default")
}

func (w *World) scenarioConflictingEdits(ctx context.Context, a, b *app.App) error {
	if e := w.Batch(ctx, "publish", []func(int) error{func(int) error { return a.EditVariable(ctx, app.Env("default"), "", "BASE", "alice") }, func(int) error { return b.EditVariable(ctx, app.Env("default"), "", "BASE", "bob") }}); e != nil {
		return e
	}
	set, e := a.ListConflicts(ctx, "default")
	if e != nil {
		return e
	}
	if len(set.Conflicts) != 1 || set.Conflicts[0].Key != "BASE" {
		return fmt.Errorf("concurrent edits not reported: %+v", set)
	}
	if _, e := a.ListVariables(ctx, "default", ""); requireCode(e, apperr.CodeEditConflict) != nil {
		return fmt.Errorf("conflicted read accepted: %v", e)
	}
	if e := requireCode(a.ResolveConflicts(ctx, "default", []string{"obsolete"}, []app.ConflictChoice{{Key: "BASE", Value: "lost"}}), apperr.CodeConflict); e != nil {
		return e
	}
	if e := a.ResolveConflicts(ctx, "default", set.Heads, []app.ConflictChoice{{Key: "BASE", Value: "resolved"}}); e != nil {
		return e
	}
	w.Model["default"]["BASE"] = "resolved"
	return w.Check(ctx, "default")
}

func (w *World) scenarioControlFork(ctx context.Context, a, b *app.App) error {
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
	if _, e := w.Devices[2].App.ListVariables(ctx, "default", ""); e != nil && requireCode(e, apperr.CodeControlForked) != nil {
		return fmt.Errorf("forked read: %v", e)
	}
	if _, e := a.ListVariables(ctx, "default", ""); e != nil {
		return e
	}
	return w.Check(ctx, "default")
}

func (w *World) scenarioTrustRoot(ctx context.Context, a, b *app.App) error {
	c, e := config.LoadProjectFrom(a.RepositoryDir)
	if e != nil {
		return e
	}
	trusted := c.ControlGenesis
	c.ControlGenesis = "sha256:" + strings.Repeat("0", 64)
	if e := config.SaveProjectTo(a.RepositoryDir, c); e != nil {
		return e
	}
	for _, op := range []func() error{func() error { _, e := a.ListVariables(ctx, "default", ""); return e }, func() error { return a.AddVariable(ctx, app.Env("default"), "", "EVIL", "x") }, func() error { _, e := a.ListMembers(ctx); return e }} {
		if e := requireCode(op(), apperr.CodeTrustRootChanged); e != nil {
			return e
		}
	}
	c.ControlGenesis = trusted
	if e := config.SaveProjectTo(a.RepositoryDir, c); e != nil {
		return e
	}
	return w.Check(ctx, "default")
}
