package app

import (
	"context"
	"fmt"
	"slices"
	"uuid"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/storage"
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
		Environments: environmentInfos(s.cfg, s.head.Control, s.cfg.CurrentEnvironment()),
		Hidden:       s.hiddenEnvironments,
	}, nil
}

// openCatalog opens a session and reads which environments storage holds.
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

func environmentInfos(cfg *config.ProjectConfig, control wsp.Control, current string) []EnvInfo {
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
	if !config.ValidEnvironmentName(name) {
		return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("invalid environment name %q", name), apperr.Params{"name": name})
	}
	s, err := a.openCatalog(ctx)
	if err != nil {
		return err
	}
	defer s.Close()
	if !s.cfg.HasEnvironment(name) {
		return apperr.New(apperr.CodeEnvironmentMissing, fmt.Sprintf("environment %q does not exist (use create to add it)", name), apperr.Params{"name": name})
	}
	previous := s.cfg.CurrentEnvironment()
	if previous == name {
		return nil
	}
	return a.setCurrent(s.workspace, name, previous)
}

// setCurrent records name as this user's environment. It is personal, so it
// goes to the local state.
func (a *App) setCurrent(workspace, name, previous string) error {
	lock, err := a.lockLocalState(context.Background())
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	local, err := a.loadLocalState(workspace)
	if err != nil {
		return err
	}
	local.Current, local.Previous = name, previous
	return a.saveLocalState(workspace, local)
}

func (a *App) SwitchPrevious(ctx context.Context) (name string, err error) {
	defer apperr.NormalizeInto(&err)
	local, err := a.loadLocal()
	if err != nil || local.Previous == "" {
		return "", fmt.Errorf("no previous environment")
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
	if !config.ValidEnvironmentName(name) {
		return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("invalid environment name %q", name), apperr.Params{"name": name})
	}
	s, err := a.openCatalog(ctx)
	if err != nil {
		return err
	}
	if s.cfg.HasEnvironmentFold(name, "") {
		s.Close()
		return apperr.New(apperr.CodeEnvironmentExists, fmt.Sprintf("environment %q already exists", name), apperr.Params{"name": name})
	}
	workspace, previous := s.workspace, s.cfg.CurrentEnvironment()
	resource := config.ResourcePrefix + a.newID()
	if err := a.changeResource(ctx, s, a.openSession, resource, "create", nil, nil, nil, func(secrets map[string]string) error {
		secrets[metaName] = name
		return nil
	}); err != nil {
		return err
	}
	return a.setCurrent(workspace, name, previous)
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
// secrets, so a mistake or a member with bad intent loses nothing. With purge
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
	return deletion, a.changeResource(ctx, s, a.openSession, resource, opRemove, nil, nil, nil, func(secrets map[string]string) error {
		secrets[metaName] = name
		secrets[metaDeleted] = "1"
		return nil
	})
}

// purge deletes the secrets of resource for good. It takes over s, opened by
// openPurgeSession. A revision that keeps only the name and the deleted mark
// replaces the rest, and a compaction removes everything older, so devices
// that read the environment before accept that it is gone instead of
// reporting a rollback.
//
// Once the tombstone is published the environment is off the list, so a
// failed compaction cannot be retried by name: the error names the
// incarnation PurgeIncarnation finishes the job with.
func (a *App) purge(ctx context.Context, s *session, resource, name, incarnation string) (int, error) {
	if err := s.mayDelete(resource); err != nil {
		s.Close()
		return 0, err
	}
	if !storage.CanDelete(s.store) {
		s.Close()
		return 0, apperr.New(apperr.CodeInvalidArgument, "this storage cannot delete stored revisions", nil)
	}
	if err := a.changeResource(ctx, s, a.openSession, resource, opRemove, nil, nil, nil, func(secrets map[string]string) error {
		clear(secrets)
		secrets[metaName] = name
		secrets[metaDeleted] = "1"
		return nil
	}); err != nil {
		return 0, err
	}
	incomplete := func(err error) error {
		return apperr.Wrap(apperr.CodePurgeIncomplete,
			fmt.Sprintf("environment %q was deleted, but its stored revisions remain", name), err,
			apperr.Params{"name": name, "incarnation": incarnation})
	}
	s, err := a.openPurgeSession(ctx)
	if err != nil {
		return 0, incomplete(err)
	}
	defer s.Close()
	result, err := s.compactResource(ctx, resource, 1)
	if err != nil {
		return 0, incomplete(err)
	}
	return result.Removed, nil
}

// checkDeletable is everything that can make deleting an environment fail, so
// a caller can find out before it does anything it cannot take back.
func checkDeletable(cfg *config.ProjectConfig, name string) error {
	if !cfg.HasEnvironment(name) {
		return apperr.New(apperr.CodeEnvironmentMissing, fmt.Sprintf("environment %q does not exist", name), apperr.Params{"name": name})
	}
	if cfg.CurrentEnvironment() == name {
		return apperr.New(
			apperr.CodeInvalidArgument,
			fmt.Sprintf("cannot delete the current environment %q (switch to another first)", name),
			apperr.Params{"name": name},
		)
	}
	return nil
}

// RenameEnvironment publishes a revision with the new name. The revisions
// stay where they are, so history is kept. Any member can.
func (a *App) RenameEnvironment(ctx context.Context, oldName, newName string) (err error) {
	defer apperr.NormalizeInto(&err)
	if !config.ValidEnvironmentName(newName) {
		return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("invalid environment name %q", newName), apperr.Params{"name": newName})
	}
	s, err := a.openCatalog(ctx)
	if err != nil {
		return err
	}
	if !s.cfg.HasEnvironment(oldName) {
		s.Close()
		return apperr.New(apperr.CodeEnvironmentMissing, fmt.Sprintf("environment %q does not exist", oldName), apperr.Params{"name": oldName})
	}
	if oldName == newName || s.cfg.HasEnvironmentFold(newName, oldName) {
		s.Close()
		return apperr.New(apperr.CodeEnvironmentExists, fmt.Sprintf("environment %q already exists", newName), apperr.Params{"name": newName})
	}
	workspace := s.workspace
	if err := a.changeResource(ctx, s, a.openSession, s.resource(oldName), "rename", nil, nil, nil, func(secrets map[string]string) error {
		secrets[metaName] = newName
		// The environment's .env file is named after it, so it moves along.
		from, to := fileKey(config.DefaultOutput(oldName)), fileKey(config.DefaultOutput(newName))
		if data, ok := secrets[from]; ok && from != to {
			if _, taken := secrets[to]; taken {
				return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("the environment already has a file %s", config.DefaultOutput(newName)), apperr.Params{"name": newName})
			}
			secrets[to] = data
			delete(secrets, from)
		}
		return nil
	}); err != nil {
		return err
	}
	// Follow the rename in this user's own choice too.
	lock, err := a.lockLocalState(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	local, err := a.loadLocalState(workspace)
	if err != nil {
		return err
	}
	if local.Current != oldName && local.Previous != oldName {
		return nil
	}
	if local.Current == oldName {
		local.Current = newName
	}
	if local.Previous == oldName {
		local.Previous = newName
	}
	return a.saveLocalState(workspace, local)
}

// PurgeIncarnation deletes the stored revisions of an environment that was
// deleted without --purge. The incarnation is the one switch --delete printed.
// An incarnation that a listed environment still uses is refused.
func (a *App) PurgeIncarnation(ctx context.Context, incarnation string) (deleted int, err error) {
	defer apperr.NormalizeInto(&err)
	if _, perr := uuid.Parse(incarnation); perr != nil {
		return 0, apperr.New(apperr.CodeInvalidArgument, "an incarnation is a UUID", nil)
	}
	s, err := a.openPurgeSession(ctx)
	if err != nil {
		return 0, err
	}
	if err := s.loadEnvironments(ctx); err != nil {
		s.Close()
		return 0, err
	}
	resource := config.ResourcePrefix + incarnation
	if err := s.mayDelete(resource); err != nil {
		s.Close()
		return 0, err
	}
	if err := checkPurgeResource(s.cfg, resource, ""); err != nil {
		s.Close()
		return 0, err
	}
	name := ""
	for _, e := range s.catalog {
		if e.resource == resource {
			name = e.name
		}
	}
	if name == "" {
		s.Close()
		return 0, apperr.New(apperr.CodeInvalidArgument, "storage holds no environment with this incarnation", nil)
	}
	return a.purge(ctx, s, resource, name, incarnation)
}

func checkPurgeResource(cfg *config.ProjectConfig, resource, except string) error {
	for _, name := range cfg.EnvironmentNames() {
		if name != except && cfg.Resource(name) == resource {
			return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("environment %q still uses this storage resource", name), apperr.Params{"name": name})
		}
	}
	return nil
}

// openPurgeSession opens a session for deleting stored revisions. Before
// anything is deleted, mayDelete checks that the policy lets this device
// compact the resource: deleting is not a right that writing to storage
// gives. A backend that cannot delete fails the first deletion, before
// anything is gone.
//
// Callers check mayDelete on the resource a name stands for before they say
// whether the name exists, so a device without the right learns nothing
// about which environments exist from the error it gets.
func (a *App) openPurgeSession(ctx context.Context) (*session, error) {
	return a.openSession(ctx)
}

// mayDelete fails unless the policy lets this device remove stored revisions
// of resource.
func (s *session) mayDelete(resource string) error {
	if !s.allows(policy.HistoryCompact, policy.Target{Env: resource}) {
		return apperr.New(apperr.CodeAccessDenied, "only a workspace admin can delete stored revisions", nil)
	}
	return nil
}
