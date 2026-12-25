package nexttrust_test

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
)

// Core tests exercise actual runtime status without importing upper
// application layers. The tagged end-to-end adapters live under test/.
func checkCandidateStatusSession(t *testing.T, session, stale *nextissuancelocal.ScaleStatusSession, status *nextissuancelocal.ScaleWorkspaceStatus) {
	t.Helper()
	v, err := session.Status(t.Context())
	if err != nil || v.Verified.Pin != status.Verified.Pin || v.LocalGeneration != status.LocalGeneration {
		t.Fatal(v, err)
	}
	if v, err := stale.Status(t.Context()); v != nil || err == nil {
		t.Fatal("stale session status accepted")
	}
}
