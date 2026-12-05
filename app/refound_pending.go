package app

import (
	"context"

	"github.com/enbu-net/enbu/pkg/apperr"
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
// still pending (errFounding).
func (s *session) refuseWhileFounding() error {
	if s.head == nil {
		return nil
	}
	if p := pendingSuccessor(s.head.Successor); p != nil {
		return errFounding(p)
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
	if !a.finishOwnFounding(ctx, *s.head.Successor) {
		return s, nil
	}
	cfg := s.cfg
	s.Close()
	return a.openControlHops(ctx, cfg, hops+1)
}

// finishOwnFounding carries and names pending carried when this device
// founded it, and reports whether it did.
func (a *App) finishOwnFounding(ctx context.Context, pending wsp.Successor) bool {
	t, err := a.openSession(ctx)
	if err != nil {
		return false
	}
	genesis, err := a.successorGenesis(ctx, t.cfg, &pending)
	founder := err == nil && genesis.Author == t.self()
	t.Close()
	if !founder {
		return false
	}
	if _, err := a.carryWhileFounding(ctx, &pending); err != nil {
		return false
	}
	final := pending
	final.Pending = false
	return a.nameSuccessor(ctx, &final, false) == nil
}
