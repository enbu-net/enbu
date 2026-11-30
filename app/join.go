package app

import (
	"context"
	"time"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/clock"
)

// ApprovalPollInterval is how often WaitForApproval looks at storage again.
const ApprovalPollInterval = 5 * time.Second

// WaitForApproval returns once the verified member list names this device,
// looking again every ApprovalPollInterval until ctx ends. It only reads:
// InitializeRepository already published the join request, and approval is
// the admin's signed Control, never anything storage says on its own.
func (a *App) WaitForApproval(ctx context.Context) (err error) {
	defer apperr.NormalizeInto(&err)
	for {
		s, err := a.openSession(ctx)
		if err == nil {
			s.Close()
			return nil
		}
		if !apperr.Is(err, apperr.CodeNotMember) {
			return err
		}
		if err := clock.Wait(ctx, a.clock(), ApprovalPollInterval); err != nil {
			return err
		}
	}
}
