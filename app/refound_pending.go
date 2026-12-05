package app

import (
	"context"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// pendingSuccessor is successor while it is still being carried, else nil.
func pendingSuccessor(successor *wsp.Successor) *wsp.Successor {
	if successor != nil && successor.Pending {
		return successor
	}
	return nil
}

// errFounding refuses a change while an admin carries the workspace to the
// successor still pending: it would stay behind. The founding ends shortly,
// and the same change then goes there; when its admin cannot finish it,
// another admin does by founding again.
func errFounding(successor *wsp.Successor) error {
	return apperr.New(apperr.CodeStorageMoved, "the workspace is being founded again; try again in a moment, or, if the admin who started it cannot finish it, ask another admin to run 'enbu storage refound'", apperr.Params{paramStorage: successor.Storage})
}

// refuseWhileFounding refuses a write while s's head names a successor
// still pending (errFounding), or, while the Control is forked, any head
// names a successor this session did not follow: the founder may have
// carried already, and a fork leaves the session where it is.
func (s *session) refuseWhileFounding() error {
	if s.head != nil {
		if p := pendingSuccessor(s.head.Successor); p != nil {
			return errFounding(p)
		}
		return nil
	}
	if s.view == nil {
		return nil
	}
	if named := unfollowedSuccessor(s.view.Heads, s.cfg.ControlGenesis); named != nil {
		return errFounding(named)
	}
	return nil
}

// unfollowedSuccessor is a successor one of heads names other than the
// workspace genesis is, or nil.
func unfollowedSuccessor(heads []*wsp.Verified, genesis string) *wsp.Successor {
	for _, h := range heads {
		if h.Successor != nil && string(h.Successor.Genesis) != genesis {
			return h.Successor
		}
	}
	return nil
}

// errOnlyAdminFounds is why a device that may not change the policy cannot found
// the workspace again.
const errOnlyAdminFounds = "only an admin can found the workspace again"

// finishingKey marks a context that carries a founding itself, so opening
// the workspace does not try to finish it again.
type finishingKey struct{}

func finishing(ctx context.Context) bool {
	v, _ := ctx.Value(finishingKey{}).(bool)
	return v
}

// finishFounding finishes, on the device that founded it, a founding that
// stopped while its successor was pending, such as one whose admin lost the
// connection while it carried: every write stays refused until it is
// finished. Another device would carry beside the founder while it still
// works, so it leaves s as it is, as does a failure.
func (a *App) finishFounding(ctx context.Context, s *session, hops int) (*session, error) {
	ctx = context.WithValue(ctx, finishingKey{}, true)
	pending := *s.head.Successor
	cfg := a.finishOwnFounding(ctx, &pending)
	if cfg == nil {
		return s, nil
	}
	s.Close()
	return a.openControlHops(ctx, cfg, hops+1)
}

// finishOwnFounding completes pending when this device founded it, and
// returns where it moved to; nil leaves writes refused until the founder's
// next operation tries again.
func (a *App) finishOwnFounding(ctx context.Context, pending *wsp.Successor) *config.ProjectConfig {
	t, err := a.openSession(ctx)
	if err != nil {
		return nil
	}
	genesis, err := a.successorGenesis(ctx, t.cfg, pending)
	founder := err == nil && genesis.Author == t.self()
	t.Close()
	if !founder {
		return nil
	}
	// Another operation of this process finishing it already carries.
	release, ok := a.Memory.foundingLock(false)
	if !ok {
		return nil
	}
	defer release()
	cfg, _, err := a.completeFounding(ctx, pending)
	if err != nil {
		return nil
	}
	return cfg
}

// completeFounding carries into pending while it is named pending, names it
// carried, and moves this device there, carrying what changed since its
// last carry (moveToSuccessor's bases), so a write that landed after the
// last carry read is not left behind.
func (a *App) completeFounding(ctx context.Context, pending *wsp.Successor) (*config.ProjectConfig, carryCount, error) {
	bases, err := a.carryWhileFounding(ctx, pending)
	if err != nil {
		return nil, carryCount{}, err
	}
	final := *pending
	final.Pending = false
	if err := a.nameSuccessor(ctx, &final, false); err != nil {
		return nil, carryCount{}, err
	}
	s, err := a.openControlView(ctx)
	if err != nil {
		return nil, carryCount{}, err
	}
	defer s.Close()
	if s.head == nil || !sameSuccessorAs(s.head.Successor, &final) {
		return nil, carryCount{}, apperr.New(apperr.CodeConflict, "the members changed while founding the workspace again; retry", nil)
	}
	return a.moveToSuccessor(ctx, s, bases)
}
