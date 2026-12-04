package app

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// ControlUsage is how much of what one load may read the workspace's Control
// history takes. Past either limit nobody can open the workspace, so from 80%
// (NearLimit) an admin founds it again (RefoundWorkspace).
type ControlUsage struct {
	Controls    int  `json:"controls"`
	MaxControls int  `json:"max_controls"`
	Bytes       int  `json:"bytes"`
	MaxBytes    int  `json:"max_bytes"`
	NearLimit   bool `json:"near_limit"`
}

// ControlUsage reports how close the Control history is to its limits.
func (a *App) ControlUsage(ctx context.Context) (usage *ControlUsage, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.openControl(ctx)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return controlUsageOf(s.view.Usage()), nil
}

func controlUsageOf(u wsp.Usage) *ControlUsage {
	return &ControlUsage{Controls: u.Controls, MaxControls: u.MaxControls, Bytes: u.Bytes, MaxBytes: u.MaxBytes, NearLimit: u.NearLimit()}
}

// RefoundResult is where RefoundWorkspace founded the workspace again.
type RefoundResult struct {
	Storage        string `json:"storage"`
	ControlGenesis string `json:"control_genesis"`
	// Carried counts the environments this device copied there. Left counts
	// those it may not read or write: each moves when a member who may write
	// it next opens the workspace.
	Carried int `json:"carried"`
	Left    int `json:"left"`
	// GHCROwner, GHCRPackage and GHCRSettingsURL name a new GHCR package,
	// which GHCR creates private to the admin: teammates need access to it.
	GHCROwner       string `json:"ghcr_owner,omitempty"`
	GHCRPackage     string `json:"ghcr_package,omitempty"`
	GHCRSettingsURL string `json:"ghcr_settings_url,omitempty"`
}

// RefoundWorkspace founds the workspace again in other storage, from its
// verified Control head: the same members, roles, environments and policy
// under a new genesis, with the current content of each environment and none
// of the history. It then names that genesis as the Control's successor, so
// every device follows by itself the next time it opens the workspace
// (followSuccessor), with no new enbu.toml or invite code; this device
// follows at once. Storage "" takes the current URL with a numbered suffix
// (NextStorageURL). The old storage keeps the history until someone deletes it.
func (a *App) RefoundWorkspace(ctx context.Context, storageURL string) (result *RefoundResult, err error) {
	defer apperr.NormalizeInto(&err)
	if a.storageOverride() != "" || a.Storage != nil {
		return nil, apperr.New(apperr.CodeInvalidArgument, "founding the workspace again cannot use a storage override", nil)
	}
	successor, moved, err := a.foundSuccessor(ctx, storageURL)
	if err != nil {
		return nil, err
	}
	if moved {
		return a.refoundResult(successor, carryCount{}), nil
	}
	if err := a.nameSuccessor(ctx, successor); err != nil {
		return nil, err
	}
	s, err := a.openControlView(ctx)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if s.head == nil || !sameSuccessorAs(s.head.Successor, successor) {
		return nil, apperr.New(apperr.CodeConflict, "the members changed while founding the workspace again; retry", nil)
	}
	_, carry, err := a.moveToSuccessor(ctx, s)
	if err != nil {
		return nil, err
	}
	return a.refoundResult(successor, carry), nil
}

func (a *App) refoundResult(successor *wsp.Successor, carry carryCount) *RefoundResult {
	result := &RefoundResult{Storage: successor.Storage, ControlGenesis: string(successor.Genesis), Carried: carry.carried, Left: carry.left}
	var init InitResult
	a.describeGHCRPackage(&init, successor.Storage)
	result.GHCROwner, result.GHCRPackage, result.GHCRSettingsURL = init.GHCROwner, init.GHCRPackage, init.GHCRSettingsURL
	return result
}

// foundSuccessor publishes, in the storage at storageURL, the genesis of the
// workspace founded again from the Control head, and copies the pending join
// requests there. Storage must be empty, or hold such a genesis this device
// signed (a retry). When opening the workspace follows a successor already
// named (a retry after a carry that stopped, or another admin's founding),
// the workspace was just founded again: it returns that one and moved, and
// founds nothing.
func (a *App) foundSuccessor(ctx context.Context, storageURL string) (_ *wsp.Successor, moved bool, _ error) {
	was, err := a.loadProject()
	if err != nil {
		return nil, false, err
	}
	s, err := a.openSession(ctx)
	if err != nil {
		return nil, false, err
	}
	defer s.Close()
	if s.cfg.ControlGenesis != was.ControlGenesis {
		return &wsp.Successor{Genesis: digest.Digest(s.cfg.ControlGenesis), Storage: s.cfg.Storage}, true, nil
	}
	successor, err := s.foundSuccessor(ctx, storageURL)
	return successor, false, err
}

func (s *session) foundSuccessor(ctx context.Context, storageURL string) (*wsp.Successor, error) {
	a := s.app
	if err := s.require(policy.PolicyChange, policy.Target{}, "only an admin can found the workspace again"); err != nil {
		return nil, err
	}
	var err error
	if storageURL == "" {
		if storageURL, err = NextStorageURL(s.cfg.Storage); err != nil {
			return nil, err
		}
	}
	if storageURL == s.cfg.Storage {
		return nil, apperr.New(apperr.CodeInvalidArgument, "found the workspace again in other storage", nil)
	}
	if err := s.checkCarriable(ctx); err != nil {
		return nil, err
	}
	next := *s.cfg
	next.Storage = storageURL
	target, err := a.openStorage(&next)
	if err != nil {
		return nil, err
	}
	genesis, err := s.publishSuccessorGenesis(ctx, target, storageURL)
	if err != nil {
		return nil, err
	}
	return &wsp.Successor{Genesis: genesis, Storage: storageURL}, nil
}

// checkCarriable refuses to found the workspace again while an environment
// this device would carry has conflicts: its current content is not decided.
func (s *session) checkCarriable(ctx context.Context) error {
	if err := s.loadEnvironments(ctx); err != nil {
		return err
	}
	for _, name := range s.cfg.EnvironmentNames() {
		resource := s.resource(name)
		if ok, err := s.canRead(resource); err != nil || !ok {
			continue
		}
		r, err := s.readResource(ctx, resource, false)
		if IsNotFoundError(err) {
			continue
		}
		if err != nil {
			return err
		}
		if len(r.conflicts) > 0 {
			return apperr.New(apperr.CodeEditConflict, fmt.Sprintf("environment %s has conflicts; run 'enbu resolve' first", strconv.Quote(name)), apperr.Params{paramName: name})
		}
	}
	return nil
}

func (s *session) publishSuccessorGenesis(ctx context.Context, target storage.Store, storageURL string) (digest.Digest, error) {
	own, err := s.app.Limits.Protocol.FindGenesis(ctx, target, s.workspace, s.self())
	if err != nil {
		return "", wspError(err)
	}
	if own != nil {
		// A retry reuses the genesis it published, but only while the
		// members it lists are still the head's: one removed since must not
		// come back there.
		if !wsp.FoundedFrom(&own.Control, &s.head.Control) {
			return "", apperr.New(apperr.CodeIncompatibleStorage, "storage holds an earlier attempt from other members; use another empty location", nil)
		}
		// Only the genesis: storage this workspace already left holds a
		// genesis this device signed too, and at least the Control naming
		// its successor, and naming it would send the successors round in a
		// circle.
		// The trust file answers too when storage hides that Control.
		controls, err := target.Discover(ctx, storage.KindControl, "")
		if err != nil {
			return "", storageError(err)
		}
		passed, err := s.app.trust().Passed(wsp.Root{Workspace: s.workspace, Genesis: own.Digest})
		if err != nil {
			return "", wspError(err)
		}
		if len(controls) != 1 || passed || string(own.Digest) == s.cfg.ControlGenesis {
			return "", apperr.New(apperr.CodeIncompatibleStorage, "storage holds an earlier founding of this workspace; use an empty location", nil)
		}
		return own.Digest, nil
	}
	controls, err := target.Discover(ctx, storage.KindControl, "")
	if err != nil {
		return "", storageError(err)
	}
	requests, err := target.DiscoverRequests(ctx)
	if err != nil {
		return "", storageError(err)
	}
	if len(controls) > 0 || len(requests) > 0 {
		return "", apperr.New(apperr.CodeIncompatibleStorage, "storage already holds a workspace; use an empty location", nil)
	}
	blob, genesis, err := wsp.NewGenesisFrom(&s.head.Control, storageURL, s.signer)
	if err != nil {
		return "", wspError(err)
	}
	if err := wsp.PublishGenesis(ctx, target, blob); err != nil {
		return "", storageError(err)
	}
	return genesis, nil
}

// successorControls and successorBytes are the room nameSuccessor keeps for
// the Control it publishes and a merge of it with a concurrent change.
const (
	successorControls = 2
	successorBytes    = 256 << 10
)

// nameSuccessor publishes the Control that names successor.
func (a *App) nameSuccessor(ctx context.Context, successor *wsp.Successor) error {
	s, err := a.openSession(ctx)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.require(policy.PolicyChange, policy.Target{}, "only an admin can found the workspace again"); err != nil {
		return err
	}
	// The Control naming the successor must itself fit what every device
	// may load, or nobody could open the old workspace to find it.
	if !s.view.Usage().RoomFor(successorControls, successorBytes) {
		return apperr.New(apperr.CodeIncompatibleStorage, "the member history is too full to name where the workspace was founded again", nil)
	}
	genesis, err := a.successorGenesis(ctx, s.cfg, successor)
	if err != nil {
		return err
	}
	v, err := s.publishMemberChange(ctx, false, func(_ *session, c *wsp.Control) error {
		// The genesis lists the members, roles and policy it was founded
		// from; any change since, such as another admin removing someone,
		// must not be undone by naming it.
		if !wsp.FoundedFrom(genesis, c) {
			return apperr.New(apperr.CodeConflict, "the members changed while founding the workspace again; retry in another empty location", nil)
		}
		c.Successor = successor
		return nil
	})
	if err != nil {
		return wspError(err)
	}
	return a.acceptControlHead(ctx, v)
}

// successorGenesis reads and verifies the genesis successor names, in its
// storage.
func (a *App) successorGenesis(ctx context.Context, cfg *config.ProjectConfig, successor *wsp.Successor) (*wsp.Control, error) {
	next := successorConfig(cfg, successor)
	target, err := a.openStorage(next)
	if err != nil {
		return nil, err
	}
	blob, err := target.FetchHead(ctx, storage.KindControl, "", successor.Genesis)
	if err != nil {
		return nil, storageError(err)
	}
	g, err := wsp.VerifyGenesis(cfg.WorkspaceID, blob, successor.Genesis)
	if err != nil {
		return nil, wspError(err)
	}
	return &g.Control, nil
}

// numberedSuffix is the "-N" a storage name founded again ends with.
var numberedSuffix = regexp.MustCompile(`-([0-9]+)$`)

// NextStorageURL is where a workspace at storageURL is founded again by
// default: its last path segment with the next number, "-2" first, keeping
// the query.
func NextStorageURL(storageURL string) (string, error) {
	u, err := url.Parse(storageURL)
	if err != nil {
		return "", apperr.Wrap(apperr.CodeInvalidArgument, "invalid storage URL", err, nil)
	}
	path := strings.TrimSuffix(u.Path, "/")
	if path == "" {
		path = "/enbu"
	}
	if m := numberedSuffix.FindStringSubmatchIndex(path); m != nil {
		n, err := strconv.Atoi(path[m[2]:m[3]])
		if err == nil {
			u.Path = path[:m[0]] + "-" + strconv.Itoa(n+1)
			return u.String(), nil
		}
	}
	u.Path = path + "-2"
	return u.String(), nil
}

func sameSuccessorAs(a, b *wsp.Successor) bool { return a != nil && b != nil && *a == *b }

// successorConfig is cfg moved to successor.
func successorConfig(cfg *config.ProjectConfig, successor *wsp.Successor) *config.ProjectConfig {
	next := *cfg
	next.Storage, next.ControlGenesis = successor.Storage, string(successor.Genesis)
	return &next
}
