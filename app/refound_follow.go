package app

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"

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
	return succ != nil && !succ.Pending && string(succ.Genesis) != s.cfg.ControlGenesis && a.storageOverride() == "" && a.Storage == nil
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
	cfg, _, err := a.moveToSuccessor(ctx, s, nil)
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
	// variants, for an environment with conflicts, are its content under
	// each candidate of every conflict; content then holds the conflicted
	// keys at none of them.
	variants []environment.Content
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
func (a *App) moveToSuccessor(ctx context.Context, s *session, bases map[string]environment.Content) (*config.ProjectConfig, carryCount, error) {
	next := successorConfig(s.cfg, s.head.Successor)
	// A genesis this device already moved past (another checkout followed
	// further) needs nothing read or carried into it: only enbu.toml
	// catches up.
	passed, err := a.trust().Passed(wsp.Root{Workspace: next.WorkspaceID, Genesis: digest.Digest(next.ControlGenesis)})
	if err != nil {
		return nil, carryCount{}, wspError(err)
	}
	if !passed {
		if err := a.carryControl(ctx, s, next); err != nil {
			return nil, carryCount{}, err
		}
	}
	staged, err := a.openSuccessorControl(ctx, next)
	if err != nil {
		return nil, carryCount{}, err
	}
	var carry []carriedEnv
	var left int
	if err = staged.view.CheckSuccessor(s.view, &s.head.Control); err != nil {
		err = wspError(err)
	}
	if err == nil && !passed {
		if carry, left, err = a.readCarry(ctx, s); err == nil {
			err = a.carryOwnRequests(ctx, s, staged.store)
		}
	}
	staged.Close()
	if err != nil {
		return nil, carryCount{}, err
	}
	count := carryCount{left: left}
	for i := range carry {
		ok, err := a.carryInto(ctx, next, &carry[i], bases[carry[i].resource])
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
	for attempt := 0; ; attempt++ {
		s := &session{app: a, ctx: ctx, store: store, cfg: cfg, workspace: cfg.WorkspaceID, acceptNewGenesis: true, deferPin: true}
		if err := a.verifyControl(ctx, s); err != nil {
			return nil, err
		}
		if s.head != nil {
			return s, nil
		}
		// Changes carried there at once fork it like any other: an admin
		// of every head joins them as it follows, or nobody could follow.
		joined, err := a.joinSuccessorFork(ctx, s, attempt)
		s.Close()
		if err != nil {
			return nil, err
		}
		if !joined {
			return nil, wspError(&wsp.ForkError{Heads: s.view.Heads})
		}
	}
}

// joinSuccessorFork publishes, in the workspace founded again that s
// verifies without trusting it yet, the merge of its competing heads when
// this device may join them. It reports whether looking again may find them
// joined. Whoever follows next brings the keys up to date as it writes.
func (a *App) joinSuccessorFork(ctx context.Context, s *session, attempt int) (bool, error) {
	if attempt >= forkRetries || a.Identities == nil {
		return false, nil
	}
	d, err := a.Identities.Load(ctx, s.workspace)
	if err != nil {
		return false, nil
	}
	defer func() { _ = d.Close() }()
	if ok, err := s.view.CanResolve(d.Signer.Public().DeviceID()); !ok || err != nil {
		return false, wspError(err)
	}
	_, err = wsp.ResolveFork(ctx, s.store, s.view, d.Signer, s.view.KeepAccepted(s.accepted))
	if _, ok := errors.AsType[*wsp.ForkError](err); ok || err == nil {
		return true, nil
	}
	return false, wspError(err)
}

// leftBehind reports whether this device, a member where s is, is no member
// of the workspace founded again that s's head names: removed there, it can
// only ask again, and its request follows the admins (requestFollowsSuccessor).
func (a *App) leftBehind(ctx context.Context, s *session) bool {
	if !a.followsSuccessor(s) {
		return false
	}
	next, err := a.openSuccessorSession(ctx, successorConfig(s.cfg, s.head.Successor))
	if err != nil {
		return apperr.Is(err, apperr.CodeNotMember)
	}
	next.Close()
	return false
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

// carryOwnRequests copies the join requests this device filed in s's storage
// to target, so a device that asked to join from an old enbu.toml or invite
// code reaches the admins where they now are. Others' requests stay behind:
// one an admin rejected there must not come back.
func (a *App) carryOwnRequests(ctx context.Context, s *session, target storage.Store) error {
	own, err := a.ownRequests(ctx, s)
	if err != nil {
		return err
	}
	return copyRefs(ctx, s, target, slices.Collect(maps.Keys(own)), true)
}

// carryPendingRequests copies, as the admin founds the workspace again, the
// join requests of devices that are no members yet to the successor s's head
// names, so a request filed before the move still reaches the admins. Those
// filed later follow by their own device (requestFollowsSuccessor).
func (a *App) carryPendingRequests(ctx context.Context, s *session) error {
	target, err := a.openStorage(successorConfig(s.cfg, s.head.Successor))
	if err != nil {
		return err
	}
	pending, err := a.requestRefs(ctx, s, func(r *wsp.PendingRequest) bool {
		_, member := s.head.Principal(r.DeviceID())
		return !member
	})
	if err != nil {
		return err
	}
	return copyRefs(ctx, s, target, slices.Collect(maps.Keys(pending)), true)
}

// readCarry reads the current content of every environment s's device reads
// that is not deleted (each variant of one with conflicts), and counts those
// it cannot read. A device with no identity here, or that is no member, carries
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
			// Its content is not decided: each way of settling it moves,
			// so the conflict shows there as it does here.
			below, variants, err := s.conflictVariants(ctx, resource, r.conflicts)
			if err != nil {
				return nil, 0, err
			}
			out = append(out, carriedEnv{resource: resource, content: below, variants: variants})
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

// carryControl publishes, in the workspace founded again from s's head,
// what that head changed since the genesis was founded from it and no
// Control there reflects yet (wsp.CarryChanges): a role or removal that
// raced the founding. A device the new head does not let make the change
// leaves it to one that may.
func (a *App) carryControl(ctx context.Context, s *session, next *config.ProjectConfig) error {
	t, err := a.openSuccessorSession(ctx, next)
	if apperr.Is(err, apperr.CodeNotMember) || apperr.Is(err, apperr.CodeNotInitialized) {
		return nil
	}
	if err != nil {
		return err
	}
	defer t.Close()
	g, ok := t.view.Get(t.view.Genesis)
	if !ok || wsp.FoundedFrom(&g.Control, &s.head.Control) {
		return nil
	}
	_, err = t.publishMemberChange(ctx, false, func(t *session, c *wsp.Control) error {
		t.view.CarryChanges(&g.Control, &s.head.Control, c)
		return nil
	})
	// Only a change this device may not make there is left to one that
	// may; any other failure stops the follow, which the next operation
	// tries again.
	if errors.Is(err, wsp.ErrNotAllowed) || errors.Is(err, wsp.ErrInvalid) || errors.Is(err, wsp.ErrControlFork) ||
		apperr.Is(err, apperr.CodeAccessDenied) || apperr.Is(err, apperr.CodeNoReaderLeft) {
		return nil
	}
	return err
}

// requestFollowsSuccessor copies the join request this device just filed to
// the workspace founded again, when an admin named one meanwhile: the
// admins left, and a follower carries only its own requests.
func (s *session) requestFollowsSuccessor(ctx context.Context) error {
	view, err := s.app.Limits.Protocol.LoadControlWith(ctx, s.store, s.app.Memory.controlMemo(), s.workspace, digest.Digest(s.cfg.ControlGenesis), nil)
	if err != nil {
		return wspError(err)
	}
	for _, head := range view.Heads {
		// Pending or not: a request filed while the founding carries may
		// come after it copied the requests.
		if head.Successor == nil {
			continue
		}
		target, err := s.app.openStorage(successorConfig(s.cfg, head.Successor))
		if err != nil {
			return err
		}
		if err := s.app.carryOwnRequests(ctx, s, target); err != nil {
			return err
		}
	}
	return nil
}
