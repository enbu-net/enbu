package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/wsp"
)

type EnvInfo struct {
	Name      string `json:"name"`
	IsCurrent bool   `json:"current"`
	// Incarnation names the environment's stored revisions: they are
	// secrets/{Incarnation}. Keep it if the environment is deleted without
	// --purge: it is how they are found later.
	Incarnation string `json:"incarnation,omitempty"`
	// Restricted means only the environment's viewers and editors may read
	// it (the default policy's "restricted" label).
	Restricted bool `json:"restricted,omitempty"`
}

// EnvCatalog is what this device knows of the environments storage holds.
type EnvCatalog struct {
	Environments []EnvInfo `json:"environments"`
	// Hidden counts the environments the policy does not let this device
	// read: their names stay inside revisions it cannot open.
	Hidden int `json:"hidden"`
}

// ListEnvironments lists the environments storage holds. Only members can
// read them: each environment names itself inside its encrypted revisions.
func (a *App) ListEnvironments(ctx context.Context) (envs []EnvInfo, err error) {
	defer apperr.NormalizeInto(&err)
	c, err := a.EnvironmentCatalog(ctx)
	return c.Environments, err
}

// EnvironmentCatalog lists the environments this device may read and counts
// the others.
func (a *App) EnvironmentCatalog(ctx context.Context) (c EnvCatalog, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.openCatalog(ctx)
	if err != nil {
		return EnvCatalog{}, err
	}
	defer s.Close()
	return EnvCatalog{
		Environments: environmentInfos(s.cfg, &s.head.Control, s.cfg.CurrentEnvironment()),
		Hidden:       s.hiddenEnvironments,
	}, nil
}

func (a *App) openCatalog(ctx context.Context) (*session, error) {
	s, err := a.openSession(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.loadEnvironments(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func environmentInfos(cfg *config.ProjectConfig, control *wsp.Control, current string) []EnvInfo {
	names := cfg.EnvironmentNames()
	envs := make([]EnvInfo, len(names))
	for i, name := range names {
		e, _ := control.Env(cfg.Resource(name))
		envs[i] = EnvInfo{
			Name:        name,
			IsCurrent:   name == current,
			Incarnation: cfg.Environments[name].Incarnation,
			Restricted:  slices.Contains(e.Labels, restrictedLabel),
		}
	}
	return envs
}

// CurrentEnvironment is the environment commands use without --env.
func (a *App) CurrentEnvironment(ctx context.Context) (name string, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.openCatalog(ctx)
	if err != nil {
		return "", err
	}
	defer s.Close()
	return s.cfg.CurrentEnvironment(), nil
}

func (a *App) SwitchEnvironment(ctx context.Context, name string) (err error) {
	defer apperr.NormalizeInto(&err)
	if !environment.ValidName(name) {
		return apperr.New(apperr.CodeInvalidArgument, msgInvalidEnvName, apperr.Params{paramName: name})
	}
	s, err := a.openCatalog(stayToResolve(ctx))
	if err != nil {
		return err
	}
	defer s.Close()
	if !s.cfg.HasEnvironment(name) {
		return apperr.New(apperr.CodeEnvironmentMissing, fmt.Sprintf("environment %q does not exist (use create to add it)", name), apperr.Params{paramName: name})
	}
	previous := s.cfg.CurrentEnvironment()
	if previous == name {
		return nil
	}
	return a.setCurrent(ctx, s.workspace, name, previous)
}

// setCurrent records name as this user's environment. It is personal, so it
// goes to the local state.
func (a *App) setCurrent(ctx context.Context, workspace, name, previous string) error {
	return a.updateLocalState(ctx, workspace, func(local *config.LocalConfig) error {
		local.Current, local.Previous = name, previous
		return nil
	})
}

func (a *App) SwitchPrevious(ctx context.Context) (name string, err error) {
	defer apperr.NormalizeInto(&err)
	local, err := a.loadLocal()
	if err != nil || local.Previous == "" {
		return "", errors.New("no previous environment")
	}
	if err := a.SwitchEnvironment(ctx, local.Previous); err != nil {
		return "", err
	}
	return local.Previous, nil
}

// CreateEnvironment publishes the first revision of a new environment, which
// holds only its name, and switches to it. Any member can.
func (a *App) CreateEnvironment(ctx context.Context, name string) (err error) {
	defer apperr.NormalizeInto(&err)
	if !environment.ValidName(name) {
		return apperr.New(apperr.CodeInvalidArgument, msgInvalidEnvName, apperr.Params{paramName: name})
	}
	s, err := a.openCatalog(ctx)
	if err != nil {
		return err
	}
	if s.cfg.HasEnvironmentFold(name, "") {
		s.Close()
		return apperr.New(apperr.CodeEnvironmentExists, fmt.Sprintf("environment %q already exists", name), apperr.Params{paramName: name})
	}
	workspace, previous := s.workspace, s.cfg.CurrentEnvironment()
	resource := environment.ResourcePrefix + a.newID()
	if _, err := a.changeResource(ctx, s, a.openSession, writeRequest{resource: resource, op: "create", change: func(content environment.Content) error {
		content.Rename(name)
		return nil
	}}); err != nil {
		return err
	}
	return a.setCurrent(ctx, workspace, name, previous)
}

// EnvironmentDeletion is what deleting an environment did to its stored
// revisions: how many it purged, or the incarnation that still names them.
type EnvironmentDeletion struct {
	Purged int `json:"purged"`
	// Incarnation is what `enbu switch --purge-incarnation` deletes the
	// revisions by later.
	Incarnation string `json:"incarnation,omitempty"`
}

// DeleteEnvironment takes an environment off the list. Any member can: it
// publishes a revision that marks the environment deleted and keeps its
// content, so a mistake or a member with bad intent loses nothing. With purge
// its stored revisions are deleted instead (admin only).
func (a *App) DeleteEnvironment(ctx context.Context, name string, purge bool) (deletion EnvironmentDeletion, err error) {
	defer apperr.NormalizeInto(&err)
	var s *session
	if purge {
		s, err = a.openPurgeSession(ctx)
		if err == nil {
			if err = s.loadEnvironments(ctx); err != nil {
				s.Close()
			}
		}
	} else {
		s, err = a.openCatalog(ctx)
	}
	if err != nil {
		return deletion, err
	}
	if purge {
		// Before saying whether the name exists.
		if err := s.mayDelete(s.resource(name)); err != nil {
			s.Close()
			return deletion, err
		}
	}
	if err := checkDeletable(s.cfg, name); err != nil {
		s.Close()
		return deletion, err
	}
	resource := s.resource(name)
	incarnation := s.cfg.Environments[name].Incarnation
	if purge {
		// A purge that stops half-way names the incarnation in its error.
		deletion.Purged, err = a.purge(ctx, s, resource, name, incarnation)
		return deletion, err
	}
	deletion.Incarnation = incarnation
	_, err = a.changeResource(ctx, s, a.openSession, writeRequest{resource: resource, op: OpRemove, change: func(content environment.Content) error {
		content.MarkDeleted(name)
		return nil
	}})
	return deletion, err
}

// checkDeletable is everything that can make deleting an environment fail, so
// a caller can find out before it does anything it cannot take back.
func checkDeletable(cfg *config.ProjectConfig, name string) error {
	if !cfg.HasEnvironment(name) {
		return environmentMissing(name)
	}
	if cfg.CurrentEnvironment() == name {
		return apperr.New(
			apperr.CodeInvalidArgument,
			fmt.Sprintf("cannot delete the current environment %q (switch to another first)", name),
			apperr.Params{paramName: name},
		)
	}
	return nil
}

// RenameEnvironment publishes a revision with the new name. The revisions
// stay where they are, so history is kept. Any member can.
func (a *App) RenameEnvironment(ctx context.Context, oldName, newName string) (err error) {
	defer apperr.NormalizeInto(&err)
	if !environment.ValidName(newName) {
		return apperr.New(apperr.CodeInvalidArgument, msgInvalidEnvName, apperr.Params{paramName: newName})
	}
	s, err := a.openCatalog(ctx)
	if err != nil {
		return err
	}
	if !s.cfg.HasEnvironment(oldName) {
		s.Close()
		return environmentMissing(oldName)
	}
	if oldName == newName || s.cfg.HasEnvironmentFold(newName, oldName) {
		s.Close()
		return apperr.New(apperr.CodeEnvironmentExists, fmt.Sprintf("environment %q already exists", newName), apperr.Params{paramName: newName})
	}
	workspace := s.workspace
	if _, err := a.changeResource(ctx, s, a.openSession, writeRequest{resource: s.resource(oldName), op: "rename", change: func(content environment.Content) error {
		content.Rename(newName)
		// The environment's .env file is named after it, so it moves along.
		from, to := environment.FileKey(environment.OutputFile(oldName)), environment.FileKey(environment.OutputFile(newName))
		if data, ok := content[from]; ok && from != to {
			if _, taken := content[to]; taken {
				return apperr.New(apperr.CodeInvalidArgument, "the environment already has a file with the name the new name gives its output", apperr.Params{paramName: newName})
			}
			content[to] = data
			delete(content, from)
		}
		return nil
	}}); err != nil {
		return err
	}
	// Follow the rename in this user's own choice too.
	return a.updateLocalState(ctx, workspace, func(local *config.LocalConfig) error {
		if local.Current != oldName && local.Previous != oldName {
			return errNoChange
		}
		if local.Current == oldName {
			local.Current = newName
		}
		if local.Previous == oldName {
			local.Previous = newName
		}
		return nil
	})
}

// environmentMissing is the error for a name that stands for no environment.
func environmentMissing(name string) error {
	return apperr.New(apperr.CodeEnvironmentMissing, fmt.Sprintf("environment %q does not exist", name), apperr.Params{paramName: name})
}
