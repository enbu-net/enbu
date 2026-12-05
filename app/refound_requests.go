package app

import (
	"context"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// leftBehind reports whether this device, a member where s is, is no member
// of the workspace founded again that s's head names: removed there, it can
// only ask again, and its request follows the admins (requestFollowsSuccessor).
func (a *App) leftBehind(ctx context.Context, s *session) bool {
	at := s
	defer func() {
		if at != s {
			at.Close()
		}
	}()
	// Founded again more than once, the chain ends where the admins are.
	for hop := 0; hop < maxStorageHops && a.followsSuccessor(at); hop++ {
		next, err := a.openSuccessorSession(ctx, successorConfig(at.cfg, at.head.Successor))
		if err != nil {
			return apperr.Is(err, apperr.CodeNotMember)
		}
		if at != s {
			at.Close()
		}
		at = next
	}
	return false
}

// requestFollowsSuccessor copies the join request this device just filed to
// the workspace founded again, when an admin named one meanwhile: the
// admins left, and a follower carries only its own requests.
func (s *session) requestFollowsSuccessor(ctx context.Context) error {
	view, err := s.app.Limits.Protocol.LoadControlWith(ctx, s.store, s.app.Memory.controlMemo(), s.workspace, digest.Digest(s.cfg.ControlGenesis), nil)
	if err != nil {
		return wspError(err)
	}
	heads, cfg := view.Heads, s.cfg
	// Founded again more than once, it follows the chain to its end.
	for range maxStorageHops {
		var next *config.ProjectConfig
		for _, head := range heads {
			// Pending or not: a request filed while the founding carries
			// may come after it copied the requests.
			if head.Successor == nil {
				continue
			}
			next = successorConfig(cfg, head.Successor)
			target, err := s.app.openStorage(next)
			if err != nil {
				return err
			}
			if err := s.app.carryOwnRequests(ctx, s, target); err != nil {
				return err
			}
		}
		if next == nil {
			return nil
		}
		heads, cfg = s.app.successorHeads(ctx, next), next
	}
	return nil
}

// successorHeads are the Control heads of the workspace founded again that
// cfg names, verified without trusting it, or none when it cannot be read:
// a request that reached it is carried on by whoever follows it.
func (a *App) successorHeads(ctx context.Context, cfg *config.ProjectConfig) []*wsp.Verified {
	t, err := a.openSuccessorControl(ctx, cfg)
	if err != nil {
		return nil
	}
	defer t.Close()
	return t.view.Heads
}
