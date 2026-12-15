package repository

import (
	"context"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

func TestArchivedHistoryOmitsOnlyMissingOrUnauthorizedVersions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		cause error
		omit  bool
	}{
		{storage.ErrNotFound, true},
		{artifact.ErrAuthority, true},
		{storage.ErrCorrupt, false},
		{artifact.ErrInvalid, false},
		{signing.ErrInvalidSignature, false},
		{context.Canceled, false},
	} {
		if got := archivedHistoryUnavailable(fmt.Errorf("read archived version: %w", tc.cause)); got != tc.omit {
			t.Errorf("%v: omit = %v, want %v", tc.cause, got, tc.omit)
		}
	}
}
