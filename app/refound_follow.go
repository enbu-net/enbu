package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"strconv"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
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
	if hops >= maxStorageHops {
		s.Close()
		return nil, apperr.New(apperr.CodeStorageMoved, "the workspace's storage keeps moving", apperr.Params{paramStorage: s.head.Successor.Storage})
	}
	cfg, _, err := a.moveToSuccessor(ctx, s)
	if err != nil && stayingToResolve(ctx) && apperr.Is(err, apperr.CodeEditConflict) {
		// The conflict that stops the move is resolved here, where it is.
		if e, ok := errors.AsType[*apperr.Error](err); ok {
			s.stoppedBy = e.Params()[paramName]
		}
		return s, nil
	}
	s.Close()
	if err != nil {
		if apperr.Is(err, apperr.CodeGHCRAccessDenied) || apperr.Is(err, apperr.CodeEditConflict) {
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
	content  environment.Content
}

// moveToSuccessor reads what this device may carry from s, verifies the
// successor's genesis, copies each environment it read there that the new
// storage holds nothing of yet and this device may write, carries its own join
// request, and only then pins the new genesis in place of the old one and
// saves enbu.toml. A carry that stops part way leaves this device where it
// was, so its next operation carries the rest. The Control head that named
// the successor was signed by a device allowed to change the policy, and the
// genesis may let nobody read what the head does not let them read, so the
// trust moves with no one to confirm it.
func (a *App) moveToSuccessor(ctx context.Context, s *session) (*config.ProjectConfig, carryCount, error) {
	next := successorConfig(s.cfg, s.head.Successor)
	// A genesis this device already moved past (another checkout followed
	// further) needs nothing read or carried into it: only enbu.toml
	// catches up.
	passed, err := a.trust().Passed(wsp.Root{Workspace: next.WorkspaceID, Genesis: digest.Digest(next.ControlGenesis)})
	if err != nil {
		return nil, carryCount{}, wspError(err)
	}
	var carry []carriedEnv
	var left int
	if !passed {
		if carry, left, err = a.readCarry(ctx, s); err != nil {
			return nil, carryCount{}, err
		}
	}
	staged, err := a.openSuccessorControl(ctx, next)
	if err != nil {
		return nil, carryCount{}, err
	}
	err = checkSuccessorGenesis(s, staged)
	if err == nil && !passed {
		err = a.carryOwnRequests(ctx, s, staged.store)
	}
	staged.Close()
	if err != nil {
		return nil, carryCount{}, err
	}
	count := carryCount{left: left}
	for i := range carry {
		ok, err := a.carryInto(ctx, next, &carry[i])
		if err != nil {
			return nil, carryCount{}, err
		}
		if ok {
			count.carried++
		} else {
			count.left++
		}
	}
	saved, err := a.trustSuccessor(ctx, s.cfg, next)
	if err != nil {
		return nil, carryCount{}, err
	}
	return saved, count, nil
}

// trustSuccessor pins next's genesis in place of was's, recording the move so
// an enbu.toml still naming was (another checkout, or a save that failed)
// follows again instead of stopping, and saves next to enbu.toml.
func (a *App) trustSuccessor(ctx context.Context, was, next *config.ProjectConfig) (*config.ProjectConfig, error) {
	from := wsp.Root{Workspace: was.WorkspaceID, Genesis: digest.Digest(was.ControlGenesis)}
	if err := a.trust().Succeed(ctx, from, digest.Digest(next.ControlGenesis), a.repositoryKey()); err != nil {
		return nil, wspError(err)
	}
	return a.saveSuccessor(ctx, was, next)
}

// openSuccessorControl verifies the workspace cfg names, founded again,
// without trusting it yet and without following anywhere else it names.
func (a *App) openSuccessorControl(ctx context.Context, cfg *config.ProjectConfig) (*session, error) {
	store, err := a.workspaceStorage(cfg)
	if err != nil {
		return nil, err
	}
	s := &session{app: a, ctx: ctx, store: store, cfg: cfg, workspace: cfg.WorkspaceID, acceptNewGenesis: true, deferPin: true}
	if err := a.verifyControl(ctx, s); err != nil {
		return nil, err
	}
	if s.head == nil {
		s.Close()
		return nil, wspError(&wsp.ForkError{Heads: s.view.Heads})
	}
	return s, nil
}

// openSuccessorSession is openSuccessorControl with this device's keys, for a
// member of the workspace founded again.
func (a *App) openSuccessorSession(ctx context.Context, cfg *config.ProjectConfig) (*session, error) {
	s, err := a.openSuccessorControl(ctx, cfg)
	if err != nil {
		return nil, err
	}
	d, err := loadDevice(ctx, a.Identities, s.workspace)
	if err != nil {
		s.Close()
		return nil, err
	}
	s.id, s.signer = d.Identity, d.Signer
	if _, ok := s.head.Principal(s.self()); !ok {
		s.Close()
		return nil, apperr.New(apperr.CodeNotMember, "this device is not a member of the workspace founded again", nil)
	}
	return s, nil
}

// checkSuccessorGenesis refuses a successor whose genesis lets a device read
// what s's Control head does not let it read.
func checkSuccessorGenesis(s, successor *session) error {
	genesis, ok := successor.view.Get(successor.view.Genesis)
	if !ok {
		return apperr.New(apperr.CodeIncompatibleStorage, "storage has no genesis for the workspace founded again", nil)
	}
	if err := wsp.CheckSuccessorGenesis(&s.head.Control, &genesis.Control); err != nil {
		return wspError(err)
	}
	return nil
}

// carryOwnRequests copies the join requests this device filed in s's storage
// to target, so a device that asked to join from an old enbu.toml or invite
// code reaches the admins where they now are. Others' requests stay behind:
// one an admin rejected there must not come back.
func (a *App) carryOwnRequests(ctx context.Context, s *session, target storage.Store) error {
	own, err := a.ownRequests(ctx, s)
	if err != nil {
		return err
	}
	refs := make([]migrationRef, 0, len(own))
	for r := range own {
		refs = append(refs, r)
	}
	return copyRefs(ctx, s, target, refs, true)
}

// readCarry reads the current content of every environment s's device reads
// that is not deleted, and counts those it cannot read or that have
// conflicts. A device with no identity here, or that is no member, carries
// nothing.
func (a *App) readCarry(ctx context.Context, s *session) ([]carriedEnv, int, error) {
	if s.signer == nil {
		d, err := loadDevice(ctx, a.Identities, s.workspace)
		if apperr.Is(err, apperr.CodeNotInitialized) {
			return nil, 0, nil // no identity here: nothing to carry
		}
		if err != nil {
			// A keyring locked for now must not move this device on without
			// carrying what only it may carry.
			return nil, 0, err
		}
		s.id, s.signer = d.Identity, d.Signer
	}
	if _, member := s.head.Principal(s.self()); !member {
		return nil, 0, nil
	}
	if err := s.loadEnvironments(ctx); err != nil {
		return nil, 0, err
	}
	var out []carriedEnv
	left := s.hiddenEnvironments
	for _, name := range s.cfg.EnvironmentNames() {
		resource := s.resource(name)
		// One this device may not read (an implicit default it was never
		// let read) moves with a member who may.
		if ok, err := s.canRead(resource); err != nil {
			return nil, 0, err
		} else if !ok {
			continue
		}
		r, err := s.readResource(ctx, resource, false)
		switch {
		case IsNotFoundError(err):
			continue
		case err != nil:
			return nil, 0, err
		case len(r.conflicts) > 0:
			// Its content is not decided, so it cannot move yet, and once
			// this device moved it could no longer resolve it here.
			ok, err := s.mayWrite(resource)
			if err != nil {
				return nil, 0, err
			}
			if ok {
				return nil, 0, apperr.New(apperr.CodeEditConflict, fmt.Sprintf("environment %s has conflicts; run 'enbu resolve' before it moves to where the workspace was founded again", strconv.Quote(name)), apperr.Params{paramName: name})
			}
			left++
			continue
		case r.content.Deleted():
			continue
		}
		out = append(out, carriedEnv{resource: resource, content: r.content})
	}
	return out, left, nil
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
	reopen := func(ctx context.Context) (*session, error) { return a.openSuccessorSession(ctx, cfg) }
	s, err := reopen(ctx)
	if err != nil {
		return false, err
	}
	if ok, err := s.mayWrite(env.resource); err != nil || !ok {
		s.Close()
		return false, err
	}
	_, err = a.changeResource(ctx, s, reopen, writeRequest{resource: env.resource, op: OpImport, change: func(content environment.Content) error {
		if len(content) > 0 {
			return errNoChange
		}
		maps.Copy(content, env.content)
		return nil
	}})
	return err == nil, err
}

// stayKey marks a context whose operation resolves conflicts where the
// workspace is, before it follows a successor.
type stayKey struct{}

// stayToResolve returns ctx for an operation that reads or resolves
// conflicts: it follows a successor as any other, unless an environment with
// conflicts stops the move, and then works where that conflict is.
func stayToResolve(ctx context.Context) context.Context {
	return context.WithValue(ctx, stayKey{}, true)
}

func stayingToResolve(ctx context.Context) bool {
	stay, _ := ctx.Value(stayKey{}).(bool)
	return stay
}
