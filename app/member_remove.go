package app

import (
	"context"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// RemoveMember removes a principal and re-encrypts every environment without
// its recipient. Plaintext the member already obtained cannot be revoked.
func (a *App) RemoveMember(ctx context.Context, deviceID string) (err error) {
	defer apperr.NormalizeInto(&err)
	device := signing.DeviceID(deviceID)
	removal := &memberRemoval{device: device}
	defer func() {
		if err == nil || apperr.Is(err, apperr.CodeReencryptIncomplete) || apperr.Is(err, apperr.CodeRemovalWriteRace) {
			a.dropJoinRequests(ctx, removal.requests)
		}
	}()
	return a.changeMembers(ctx, true, removal, []policy.Request{{Action: policy.MemberRemove, Target: policy.Target{Device: deviceID}}}, func(s *session, c *wsp.Control) error {
		if _, member := c.Principal(device); !member {
			return apperr.New(apperr.CodeInvalidArgument, msgNotMember, nil)
		}
		if !removal.listed {
			// Only the requests sent before the removal: one the device
			// sends once removed asks to join again.
			removal.listed, removal.requests = true, s.requestsOf(ctx, device)
		}
		c.RemovePrincipal(device)
		if err := requireAdmin(c); err != nil {
			return err
		}
		// The current Control still authorizes the member's last writes.
		// After publishing the new Control, those writes need a checkpoint.
		if err := s.acceptCurrentStates(ctx); err != nil {
			return err
		}
		latest, err := a.openControlView(ctx)
		if err != nil {
			return err
		}
		head, err := latest.view.Head()
		if err != nil {
			return err
		}
		if head.Digest != s.head.Digest || latest.cfg.Storage != s.cfg.Storage {
			return apperr.New(apperr.CodeConflict, "workspace membership or storage changed during removal; retry", nil)
		}
		return nil
	})
}
