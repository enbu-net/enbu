//go:build fixture

package nextpinlocal

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

// CompleteIssuanceAfterPinForTest injects a failure *after* the real
// verified pin CAS and before exact pending cleanup. This fixture-only
// hook delegates the same production proof and lock checks; it cannot
// bypass verification or create raw pin state. Not in normal builds.
func (s *Store) CompleteIssuanceAfterPinForTest(ctx context.Context, r *nexttrust.CandidatePinReceipt, expected uint64, afterPin func() error) (*nexttrust.CandidatePinState, error) {
	return s.completeIssuance(ctx, r, expected, afterPin)
}
