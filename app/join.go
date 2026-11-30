package app

import (
	"context"
	"time"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/clock"
)

// ApprovalPollInterval is how often WaitForApproval looks at storage again.
const ApprovalPollInterval = 5 * time.Second

// maxApprovalPollFailures is how many looks in a row may fail for a reason
// enbu cannot name (a dropped connection, a registry 5xx) before the wait
// gives up. A wait can last hours, so one such failure must not end it.
const maxApprovalPollFailures = 5

// WaitForApproval returns once the verified member list names this device,
// looking again every ApprovalPollInterval until ctx ends. It only reads:
// InitializeRepository already published the join request, and approval is
// the admin's signed Control, never anything storage says on its own.
// Errors with a code of their own (a forked Control, a changed trust root,
// GHCR refusing the account) end the wait at once.
func (a *App) WaitForApproval(ctx context.Context) (err error) {
	defer apperr.NormalizeInto(&err)
	failures := 0
	for {
		s, err := a.openSession(ctx)
		switch {
		case err == nil:
			s.Close()
			return nil
		case apperr.Is(err, apperr.CodeNotMember):
			failures = 0
		case ctx.Err() == nil && transient(err) && failures < maxApprovalPollFailures:
			failures++
		default:
			return err
		}
		if err := clock.Wait(ctx, a.clock(), ApprovalPollInterval); err != nil {
			return err
		}
	}
}

// transient reports an error no code classifies, or one that says a service
// is unavailable: the kinds a later look may not meet again.
func transient(err error) bool {
	code := apperr.CodeOf(err)
	return code == apperr.CodeInternal || code == apperr.CodeUnavailable
}
