package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// forkRetries bounds how often openControl looks at a fork again, which
// happens when two admins join the same fork at once. The last two looks
// join whatever they find, in case the admin this device yielded to went
// away or joined at the same moment.
const forkRetries = 6

// joinFork joins the fork s found on the given attempt of opening the
// workspace, and reports whether opening it again may find it joined.
func (a *App) joinFork(ctx context.Context, s *session, attempt int) (bool, error) {
	switch {
	case attempt > 0 && attempt < forkRetries-2 && a.yieldsJoin(ctx, s):
		// This device's join raced another admin's: look again while
		// that one joins them.
		return true, nil
	case attempt < forkRetries:
		return a.resolveFork(ctx, s)
	}
	return false, nil
}

// yieldsJoin reports whether this device should leave a fork it found again
// to another admin: it wrote one of the heads, and not the one with the
// largest digest. Two admins that join the same fork at once publish two
// joins, which fork again; joining those at once again would go on forever,
// so only the author of the largest head joins them, and the other looks
// again. Only within one operation's retries: an admin whose join was left
// for one that went away joins on its last attempts.
func (a *App) yieldsJoin(ctx context.Context, s *session) bool {
	if a.Identities == nil {
		return false
	}
	d, err := a.Identities.Load(ctx, s.workspace)
	if err != nil {
		return false
	}
	defer func() { _ = d.Close() }()
	heads := s.view.Heads
	if len(heads) < 2 {
		return false
	}
	largest := slices.MaxFunc(heads, func(x, y *wsp.Verified) int { return strings.Compare(string(x.Digest), string(y.Digest)) })
	self := d.Signer.Public().DeviceID()
	return largest.Author != self && slices.ContainsFunc(heads, func(h *wsp.Verified) bool { return h.Author == self })
}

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
