package app

import (
	"context"
	"fmt"
	"uuid"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
)

type EnvInfo struct {
	Name      string `json:"name"`
	IsCurrent bool   `json:"current"`
	// Incarnation names the environment's stored revisions. Keep it if the
	// environment is deleted without --purge: it is how they are found later.
	Incarnation string `json:"incarnation,omitempty"`
}

func (a *App) ListEnvironments() (envs []EnvInfo, err error) {
	defer apperr.NormalizeInto(&err)

	cfg, err := a.loadProject()
	if err != nil {
		return nil, err
	}

	return environmentInfos(cfg, cfg.CurrentEnvironment()), nil
}

func environmentInfos(cfg *config.ProjectConfig, current string) []EnvInfo {
	names := cfg.EnvironmentNames()

	envs := make([]EnvInfo, len(names))
	for i, name := range names {
		envs[i] = EnvInfo{
			Name:        name,
			IsCurrent:   name == current,
			Incarnation: cfg.Environments[name].Incarnation,
		}
	}
	return envs
}

func (a *App) CurrentEnvironment() (name string, err error) {
	defer apperr.NormalizeInto(&err)

	cfg, err := a.loadProject()
	if err != nil {
		return "", err
	}
	return cfg.CurrentEnvironment(), nil
}

func (a *App) SwitchEnvironment(name string) (err error) {
	defer apperr.NormalizeInto(&err)

	if !config.ValidEnvironmentName(name) {
		return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("invalid environment name %q", name), apperr.Params{"name": name})
	}
	cfg, err := a.loadProject()
	if err != nil {
		return err
	}
	if _, err := uuid.Parse(cfg.WorkspaceID); err != nil {
		lock, err := a.lockProject(context.Background())
		if err != nil {
			return err
		}
		defer func() { _ = lock.Close() }()
		cfg, err = a.loadProject()
		if err != nil {
			return err
		}
	}

	if !cfg.HasEnvironment(name) && (len(cfg.Environments) != 0 || name != "default") {
		return apperr.New(apperr.CodeEnvironmentMissing, fmt.Sprintf("environment %q does not exist (use create to add it)", name), apperr.Params{"name": name})
	}

	previous := cfg.CurrentEnvironment()
	if previous == name {
		return nil
	}
	return a.setCurrent(cfg, name, previous)
}

// setCurrent records name as this user's environment. It is personal, so it
// goes to the local state, not to the shared enbu.toml. An enbu.toml with no
// workspace yet has no local state, so there it sets the team default.
func (a *App) setCurrent(cfg *config.ProjectConfig, name, previous string) error {
	if _, err := uuid.Parse(cfg.WorkspaceID); err != nil {
		cfg.SetDefault(name)
		return a.saveProject(cfg)
	}
	local, err := a.loadLocalState(cfg.WorkspaceID)
	if err != nil {
		return err
	}
	local.Current, local.Previous = name, previous
	return a.saveLocalState(cfg.WorkspaceID, local)
}

func (a *App) SwitchPrevious() (name string, err error) {
	defer apperr.NormalizeInto(&err)

	local, err := a.loadLocal()
	if err != nil || local.Previous == "" {
		return "", fmt.Errorf("no previous environment")
	}

	if err := a.SwitchEnvironment(local.Previous); err != nil {
		return "", err
	}
	return local.Previous, nil
}

func (a *App) CreateEnvironment(name string) (err error) {
	defer apperr.NormalizeInto(&err)

	if !config.ValidEnvironmentName(name) {
		return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("invalid environment name %q", name), apperr.Params{"name": name})
	}
	lock, err := a.lockProject(context.Background())
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()

	cfg, err := a.loadProject()
	if err != nil {
		if !apperr.Is(err, apperr.CodeConfigNotFound) {
			return err
		}
		cfg = a.newProject(name)
		if err := a.saveProject(cfg); err != nil {
			return err
		}
		return nil
	}

	if err := cfg.AddEnvironmentWithID(name, a.newID); err != nil {
		return err
	}

	previous := cfg.CurrentEnvironment()
	if err := a.saveProject(cfg); err != nil {
		return err
	}
	return a.setCurrent(cfg, name, previous)
}

// EnvironmentDeletion is what deleting an environment did to its stored
// revisions: how many it purged, or the incarnation that still names them.
type EnvironmentDeletion struct {
	Purged int `json:"purged"`
	// Incarnation is what `enbu switch --purge-incarnation` deletes the
	// revisions by later; enbu.toml no longer names it.
	Incarnation string `json:"incarnation,omitempty"`
}

// DeleteEnvironment removes an environment from enbu.toml. With purge its
// stored revisions are deleted too (admin only). Every check runs first, so a
// deletion that would be refused never deletes secrets: the revisions go only
// when the environment can really be removed, and the environment stays in
// enbu.toml until they are gone so a failure halfway can simply be repeated.
func (a *App) DeleteEnvironment(ctx context.Context, name string, purge bool) (deletion EnvironmentDeletion, err error) {
	defer apperr.NormalizeInto(&err)
	lock, err := a.lockProject(ctx)
	if err != nil {
		return deletion, err
	}
	defer func() { _ = lock.Close() }()
	if err := ctx.Err(); err != nil {
		return deletion, err
	}

	cfg, err := a.loadProject()
	if err != nil {
		return deletion, err
	}
	if err := checkDeletable(cfg, name); err != nil {
		return deletion, err
	}
	if purge {
		s, err := a.openPurgeSession(ctx)
		if err != nil {
			return deletion, err
		}
		defer s.Close()
		if err := checkDeletable(s.cfg, name); err != nil {
			return deletion, err
		}
		resource := s.cfg.Resource(name)
		if resource != cfg.Resource(name) || s.cfg.WorkspaceID != cfg.WorkspaceID || s.cfg.Storage != cfg.Storage {
			return deletion, apperr.New(apperr.CodeConflict, "environment configuration changed during deletion", nil)
		}
		if err := checkPurgeResource(s.cfg, resource, name); err != nil {
			return deletion, err
		}
		cfg = s.cfg
		if deletion.Purged, err = s.purgeResource(ctx, resource); err != nil {
			return deletion, err
		}
	} else {
		deletion.Incarnation = cfg.Environments[name].Incarnation
	}
	if err := cfg.RemoveEnvironment(name); err != nil {
		return deletion, err
	}
	return deletion, a.saveProject(cfg)
}

// checkDeletable is everything that can make deleting an environment fail, so
// a caller can find out before it does anything it cannot take back.
func checkDeletable(cfg *config.ProjectConfig, name string) error {
	if cfg.CurrentEnvironment() == name {
		return apperr.New(
			apperr.CodeInvalidArgument,
			fmt.Sprintf("cannot delete the current environment %q (switch to another first)", name),
			apperr.Params{"name": name},
		)
	}
	if !cfg.HasEnvironment(name) {
		return apperr.New(apperr.CodeEnvironmentMissing, fmt.Sprintf("environment %q does not exist", name), apperr.Params{"name": name})
	}
	return nil
}

func (a *App) RenameEnvironment(oldName, newName string) (err error) {
	defer apperr.NormalizeInto(&err)
	lock, err := a.lockProject(context.Background())
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()

	cfg, err := a.loadProject()
	if err != nil {
		return err
	}

	if err := cfg.RenameEnvironment(oldName, newName); err != nil {
		return err
	}
	if err := a.saveProject(cfg); err != nil {
		return err
	}
	// Follow the rename in this user's own choice too.
	if _, err := uuid.Parse(cfg.WorkspaceID); err != nil {
		return nil
	}
	local, err := a.loadLocalState(cfg.WorkspaceID)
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
	return a.saveLocalState(cfg.WorkspaceID, local)
}

// PurgeIncarnation deletes the stored revisions of an environment that was
// deleted without --purge, which only forgot where they are. The incarnation is
// the one switch --delete printed (it is also in enbu.toml's git history). An
// incarnation that a current environment still uses is refused.
func (a *App) PurgeIncarnation(ctx context.Context, incarnation string) (deleted int, err error) {
	defer apperr.NormalizeInto(&err)
	if _, perr := uuid.Parse(incarnation); perr != nil {
		return 0, apperr.New(apperr.CodeInvalidArgument, "an incarnation is a UUID", nil)
	}
	lock, err := a.lockProject(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = lock.Close() }()
	cfg, err := a.loadProject()
	if err != nil {
		return 0, err
	}
	resource := "secrets/" + incarnation
	if err := checkPurgeResource(cfg, resource, ""); err != nil {
		return 0, err
	}
	s, err := a.openPurgeSession(ctx)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	if s.cfg.WorkspaceID != cfg.WorkspaceID || s.cfg.Storage != cfg.Storage {
		return 0, apperr.New(apperr.CodeConflict, "workspace configuration changed during purge", nil)
	}
	if err := checkPurgeResource(s.cfg, resource, ""); err != nil {
		return 0, err
	}
	return s.purgeResource(ctx, resource)
}

func checkPurgeResource(cfg *config.ProjectConfig, resource, except string) error {
	for _, name := range cfg.EnvironmentNames() {
		if name != except && cfg.Resource(name) == resource {
			return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("environment %q still uses this storage resource", name), apperr.Params{"name": name})
		}
	}
	return nil
}

// openPurgeSession opens a session and checks that this device may delete
// before anything is deleted. Deleting is not a right that writing to storage
// gives. A backend that cannot delete fails the first deletion, before
// anything is gone.
func (a *App) openPurgeSession(ctx context.Context) (*session, error) {
	s, err := a.openSession(ctx)
	if err != nil {
		return nil, err
	}
	if p, _ := s.head.Principal(s.self()); !p.Admin {
		s.Close()
		return nil, apperr.New(apperr.CodeAccessDenied, "only a workspace admin can delete stored revisions", nil)
	}
	return s, nil
}

func (s *session) purgeResource(ctx context.Context, resource string) (deleted int, err error) {
	scope := storage.StateScope(s.workspace, resource)
	revs, err := s.store.Discover(ctx, storage.KindState, scope)
	if err != nil {
		return 0, storageError(err)
	}
	for _, rev := range revs {
		if err := s.store.Delete(ctx, storage.KindState, scope, rev); err != nil && !errorsIsNotFound(err) {
			return deleted, fmt.Errorf("deleting revision %s after %d deleted: %w", rev.Encoded(), deleted, storageError(err))
		}
		deleted++
	}
	// The resource is gone, and so is what its records excused. Records
	// are deleted only once no Control lists them, and every record in the
	// scope goes, so a purge run again cleans up after a failed one.
	if len(s.head.CompactionRecords(resource)) > 0 {
		if err := s.setCompactions(ctx, resource, nil, "purging"); err != nil {
			return deleted, err
		}
	}
	records, err := s.store.Discover(ctx, storage.KindCompaction, scope)
	if err != nil {
		return deleted, storageError(err)
	}
	if err := s.deleteCompactions(ctx, scope, records); err != nil {
		return deleted, err
	}
	return deleted, nil
}
