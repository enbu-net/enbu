package simulation

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/environment"
)

func (w *World) PortableConfig(ctx context.Context) error {
	a := w.Devices[0].App
	for _, name := range []string{"prod", "staging"} {
		if err := a.CreateEnvironment(ctx, name); err != nil {
			return err
		}
		if err := a.AddVariable(ctx, app.Env(name), "", "TOKEN", name+"-private"); err != nil {
			return err
		}
		w.Model[name] = map[string]string{"TOKEN": name + "-private"}
	}
	rejected := func(run func() error, code apperr.Code, offline bool) error {
		before, err := a.ListEnvironments(ctx)
		if err != nil {
			return err
		}
		selection, err := a.CurrentEnvironment(ctx)
		if err != nil {
			return err
		}
		start := len(w.Tape.Recording.Entries)
		if err := requireCode(run(), code); err != nil {
			return err
		}
		if offline {
			for _, entry := range w.Tape.Recording.Entries[start:] {
				if entry.Kind == "storage-request" {
					return fmt.Errorf("invalid environment name reached storage")
				}
			}
		}
		after, err := a.ListEnvironments(ctx)
		if err != nil || !slices.Equal(after, before) {
			return fmt.Errorf("rejected name changed the environments: %v", err)
		}
		current, err := a.CurrentEnvironment(ctx)
		if err != nil || current != selection {
			return fmt.Errorf("rejected name changed personal selection: %v", err)
		}
		return nil
	}
	for _, name := range []string{"", ".", "..", "prod.", "../escape", "x/y", `x\y`, "C:prod", "null\x00name", "prod ", "é", "e\u0301", "prоd", "%2fescape", "enbu:name", strings.Repeat("a", 101)} {
		for _, run := range []func() error{
			func() error { return a.CreateEnvironment(ctx, name) },
			func() error { return a.RenameEnvironment(ctx, "staging", name) },
			func() error { return a.SwitchEnvironment(ctx, name) },
		} {
			if err := rejected(run, apperr.CodeInvalidArgument, true); err != nil {
				return fmt.Errorf("unsafe name %q: %w", name, err)
			}
		}
	}
	// Names that differ only in letter case would write one file on macOS
	// and Windows.
	if err := rejected(func() error { return a.CreateEnvironment(ctx, "PROD") }, apperr.CodeEnvironmentExists, false); err != nil {
		return err
	}
	if err := rejected(func() error { return a.RenameEnvironment(ctx, "staging", "PROD") }, apperr.CodeEnvironmentExists, false); err != nil {
		return err
	}
	if err := rejected(func() error { return a.RenameEnvironment(ctx, "prod", "prod") }, apperr.CodeEnvironmentExists, false); err != nil {
		return err
	}
	lineage, err := environmentResource(ctx, a, "prod")
	if err != nil {
		return err
	}
	if err := a.RenameEnvironment(ctx, "prod", "PROD"); err != nil {
		return err
	}
	w.Model["PROD"] = w.Model["prod"]
	delete(w.Model, "prod")
	if renamed, err := environmentResource(ctx, a, "PROD"); err != nil || renamed != lineage {
		return fmt.Errorf("case-only rename replaced storage lineage: %v", err)
	}
	if err := w.Share(0); err != nil {
		return err
	}
	for _, env := range []string{"default", "PROD", "staging"} {
		if err := w.Check(ctx, env); err != nil {
			return err
		}
	}
	return nil
}

// environmentResource is the storage resource of env as a lists it.
func environmentResource(ctx context.Context, a *app.App, env string) (string, error) {
	envs, err := a.ListEnvironments(ctx)
	if err != nil {
		return "", err
	}
	for _, e := range envs {
		if e.Name == env {
			return environment.ResourcePrefix + e.Incarnation, nil
		}
	}
	return "", fmt.Errorf("environment %q is not listed", env)
}

// withEnvironments fills cfg with the environments a lists, as a session does,
// so cfg.Resource names their storage.
func withEnvironments(ctx context.Context, a *app.App, cfg *config.ProjectConfig) error {
	envs, err := a.ListEnvironments(ctx)
	if err != nil {
		return err
	}
	cfg.Environments = map[string]config.EnvironmentConfig{}
	for _, e := range envs {
		cfg.Environments[e.Name] = config.EnvironmentConfig{Output: environment.OutputFile(e.Name), Incarnation: e.Incarnation}
	}
	return nil
}
