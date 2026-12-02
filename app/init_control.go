package app

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// ensureControl verifies the workspace's Control, creating the genesis Control
// when the storage has none and this repository has no trusted genesis yet. On
// return s.view and s.head describe the verified DAG.
func (a *App) ensureControl(ctx context.Context, s *session, founder wsp.Principal) error {
	pinned, err := a.trust().Pinned(s.workspace)
	if err != nil && !s.acceptNewGenesis {
		return err
	}
	switch {
	case s.cfg.ControlGenesis == "":
		if err := a.foundWorkspace(ctx, s, founder, pinned); err != nil {
			return err
		}
	case !s.acceptNewGenesis && pinned == (wsp.Root{}):
		if err := s.recognizeOwnFounding(ctx); err != nil {
			return err
		}
	}
	// A genesis the repository trusts but storage lacks is reported by verifyControl
	// as incompatible storage; trust is never re-rooted silently.
	return a.verifyControl(ctx, s)
}

// foundWorkspace founds a new workspace for a repository whose enbu.toml names
// no genesis yet.
func (a *App) foundWorkspace(ctx context.Context, s *session, founder wsp.Principal, pinned wsp.Root) error {
	// Accepting replaces a pin with the genesis enbu.toml names; with none
	// named there is nothing to accept, only a new workspace to found.
	if s.acceptNewGenesis {
		return apperr.New(apperr.CodeInvalidArgument, "--accept-new-genesis needs the control_genesis an admin shared in enbu.toml", nil)
	}
	// A device that already trusts a genesis for this workspace must not
	// found another one: emptied storage would otherwise re-root its trust.
	if pinned != (wsp.Root{}) {
		return wspError(&wsp.TrustRootChangedError{Pinned: pinned, Configured: wsp.Root{Workspace: s.workspace}})
	}
	genesis, err := a.foundGenesis(ctx, s, founder)
	if err != nil {
		return err
	}
	s.cfg.ControlGenesis = string(genesis)
	if err := a.saveProject(s.cfg); err != nil {
		return err
	}
	s.founded = true
	return nil
}

// recognizeOwnFounding sets s.founded when the genesis enbu.toml names, which
// this device has not pinned yet, is one this device signed.
func (s *session) recognizeOwnFounding(ctx context.Context) error {
	// A genesis this device signed and has not pinned yet is its own
	// founding, left by an attempt that stopped before pinning it. Only
	// its signing key can sign one, so this hands trust to nobody else.
	// A genesis storage lacks falls through to verifyControl, which reports
	// it; any other storage failure is returned so it can be retried.
	blob, err := s.store.FetchHead(ctx, storage.KindControl, "", digest.Digest(s.cfg.ControlGenesis))
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return storageError(err)
	}
	if err == nil {
		v, err := wsp.VerifyGenesis(s.workspace, blob, digest.Digest(s.cfg.ControlGenesis))
		s.founded = err == nil && v.Author == s.self()
	}
	return nil
}
