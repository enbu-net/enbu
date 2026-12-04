package app

import (
	"context"
	"maps"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
)

// followsSuccessor reports whether s's Control head names a successor this
// device has not moved to yet. A device whose storage is fixed (a storage
// override, or a store handed in) stays where it is.
func (a *App) followsSuccessor(s *session) bool {
	succ := s.head.Successor
	return succ != nil && string(succ.Genesis) != s.cfg.ControlGenesis && a.storageOverride() == "" && a.Storage == nil
}

// followSuccessor moves this device to the workspace an admin founded again
// (RefoundWorkspace), whose genesis the Control head names: it carries what it
// may, trusts the new genesis instead of the old one, saves both to enbu.toml
// and opens the workspace there.
func (a *App) followSuccessor(ctx context.Context, s *session, hops int) (*session, error) {
	defer s.Close()
	if hops >= maxStorageHops {
		return nil, apperr.New(apperr.CodeStorageMoved, "the workspace's storage keeps moving", apperr.Params{paramStorage: s.head.Successor.Storage})
	}
	cfg, _, err := a.moveToSuccessor(ctx, s)
	if err != nil {
		if apperr.Is(err, apperr.CodeGHCRAccessDenied) {
			return nil, err
		}
		return nil, apperr.Wrap(apperr.CodeStorageMoved, "could not follow the workspace to where it was founded again", err, apperr.Params{paramStorage: s.head.Successor.Storage})
	}
	return a.openControlHops(ctx, cfg, hops+1)
}

// carryCount is what a move to a successor carried, and what it left for
// other members.
type carryCount struct{ carried, left int }

// carriedEnv is an environment's current content, read where it was.
type carriedEnv struct {
	resource string
	content  envContent
}

// moveToSuccessor reads what this device may carry from s, verifies and pins
// the successor's genesis in place of the old one, saves enbu.toml, and
// copies each environment it read there that the new storage holds nothing
// of yet and this device may write. The Control head that named the
// successor was signed by a device allowed to change the policy, so the trust
// moves with no one to confirm it.
func (a *App) moveToSuccessor(ctx context.Context, s *session) (*config.ProjectConfig, carryCount, error) {
	succ := s.head.Successor
	carry, left := a.readCarry(ctx, s)
	next := successorConfig(s.cfg, succ)
	store, err := a.workspaceStorage(next)
	if err != nil {
		return nil, carryCount{}, err
	}
	moved := &session{app: a, ctx: ctx, store: store, cfg: next, workspace: next.WorkspaceID, acceptNewGenesis: true}
	if err := a.verifyControl(ctx, moved); err != nil {
		return nil, carryCount{}, err
	}
	saved, err := a.saveSuccessor(ctx, s.cfg, next)
	if err != nil {
		return nil, carryCount{}, err
	}
	count := carryCount{left: left}
	for i := range carry {
		ok, err := a.carryInto(ctx, saved, &carry[i])
		if err != nil {
			return nil, carryCount{}, err
		}
		if ok {
			count.carried++
		} else {
			count.left++
		}
	}
	return saved, count, nil
}

// readCarry reads the current content of every environment s's device reads
// that is not deleted, and counts those it cannot read. A device with no
// identity here, or that is no member, carries nothing.
func (a *App) readCarry(ctx context.Context, s *session) ([]carriedEnv, int) {
	if s.signer == nil {
		d, err := loadDevice(ctx, a.Identities, s.workspace)
		if err != nil {
			return nil, 0
		}
		s.id, s.signer = d.Identity, d.Signer
	}
	if _, member := s.head.Principal(s.self()); !member || s.loadEnvironments(ctx) != nil {
		return nil, 0
	}
	var out []carriedEnv
	for _, name := range s.cfg.EnvironmentNames() {
		resource := s.resource(name)
		r, err := s.readResource(ctx, resource, false)
		if err != nil || len(r.conflicts) > 0 || r.content.deleted() {
			continue
		}
		out = append(out, carriedEnv{resource: resource, content: r.content})
	}
	return out, s.hiddenEnvironments
}

// saveSuccessor saves next to enbu.toml in place of was, keeping whatever
// else changed there since, unless another process here moved first.
func (a *App) saveSuccessor(ctx context.Context, was, next *config.ProjectConfig) (*config.ProjectConfig, error) {
	lock, err := a.lockProject(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	current, err := a.loadProject()
	if err != nil {
		return nil, err
	}
	if current.ControlGenesis == next.ControlGenesis && current.Storage == next.Storage {
		return current, nil
	}
	if current.WorkspaceID != was.WorkspaceID || current.ControlGenesis != was.ControlGenesis {
		return nil, apperr.New(apperr.CodeConflict, "workspace configuration changed while following it; retry", nil)
	}
	current.Storage, current.ControlGenesis = next.Storage, next.ControlGenesis
	path, err := config.ProjectConfigPathFrom(a.RepositoryDir)
	if err != nil {
		return nil, err
	}
	if err := config.SaveProjectTo(filepath.Dir(path), current); err != nil {
		return nil, err
	}
	return current, nil
}

// carryInto publishes env's content in the workspace cfg names, as the
// first revision of its resource, unless someone carried it already. It
// reports false when this device may not write it there.
func (a *App) carryInto(ctx context.Context, cfg *config.ProjectConfig, env *carriedEnv) (bool, error) {
	reopen := func(ctx context.Context) (*session, error) { return a.openSessionWith(ctx, cfg) }
	s, err := reopen(ctx)
	if err != nil {
		return false, err
	}
	if ok, err := s.mayWrite(env.resource); err != nil || !ok {
		s.Close()
		return false, err
	}
	_, err = a.changeResource(ctx, s, reopen, writeRequest{resource: env.resource, op: OpImport, change: func(content envContent) error {
		if len(content) > 0 {
			return errNoChange
		}
		maps.Copy(content, env.content)
		return nil
	}})
	return err == nil, err
}
