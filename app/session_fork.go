package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// forkRetries bounds how often openControl joins a fork again, which happens
// when two admins join the same fork at once.
const forkRetries = 3

// resolveFork publishes the 3-way merge of the competing heads (see
// wsp.Merge), keeping the branch this device accepted first. It reports false, publishing nothing, when this device
// is not an admin of every head.
func (a *App) resolveFork(ctx context.Context, s *session) (bool, error) {
	if a.Identities == nil {
		return false, nil
	}
	d, err := a.Identities.Load(ctx, s.workspace)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // a device without keys cannot join the heads; it reports the fork
	}
	if err != nil {
		return false, identityError(fmt.Errorf("loading identity: %w", err))
	}
	defer func() { _ = d.Close() }()
	signer := d.Signer
	author := signer.Public().DeviceID()
	if ok, err := s.view.CanResolve(author); !ok || err != nil {
		return false, wspError(err)
	}
	// Keep the branch this device accepted first, so a device that lost its
	// role cannot void it by forking from an older Control (wsp.KeepAccepted).
	v, err := wsp.ResolveFork(ctx, s.store, s.view, signer, s.view.KeepAccepted(s.accepted))
	if _, ok := errors.AsType[*wsp.ForkError](err); ok {
		return true, nil // another admin joined it at the same time; join again
	}
	if err != nil {
		return false, wspError(err)
	}
	if err := a.acceptControlHead(ctx, v); err != nil {
		return false, err
	}
	if err := a.carryResolution(ctx, s, v); err != nil {
		return false, err
	}
	// The resolution may have dropped readers the current keys are still
	// wrapped for, so it replaces them exactly as a removal does. A failure
	// fails the operation that joined, even a read: the join is published and
	// is not retried, so this is the only moment that tells the admin. The
	// next push to an environment re-encrypts what is left of it.
	if err := a.reencryptAll(ctx, nil); err != nil {
		return false, apperr.Wrap(apperr.CodeReencryptIncomplete, "member changes were joined but re-encryption is incomplete; run 'enbu push' in each environment to finish", err, nil)
	}
	return true, nil
}
