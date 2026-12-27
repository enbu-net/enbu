package nexttrust

import (
	"errors"
	"math"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// This exercises the pure decision using private test-constructed shape
// values only. Actual opaque receipt production is separately verified
// by genuine signed OCI fixture readback.
func TestCandidatePinSameStatementAlternateEnvelopeAndOverflow(t *testing.T) {
	t.Parallel()
	root := nextwire.RecordRef{Statement: nextwire.StatementID{1}, Object: nextwire.ObjectID{2}}
	old := CandidatePinValue{Workspace: nextwire.WorkspaceID(root.Statement[:16]), Scope: nextwire.ScopeID{1}, Device: nextwire.DeviceID{1}, Root: root, Grant: nextwire.RecordRef{Statement: nextwire.StatementID{3}, Object: nextwire.ObjectID{4}}, Anchor: nextwire.RecordRef{Statement: nextwire.StatementID{5}, Object: nextwire.ObjectID{6}}, Term: 1}
	gen := &CandidatePinReceipt{proof: candidatePinGenesis, value: old}
	current, changed, err := ApplyCandidatePin(nil, gen, 0)
	if err != nil || !changed || current == nil {
		t.Fatal(current, changed, err)
	}
	alternate := old
	alternate.Anchor.Object[0] ^= 1
	if out, changed, err := ApplyCandidatePin(current, &CandidatePinReceipt{proof: candidatePinGenesis, value: alternate}, 1); out != nil || changed || !errors.Is(err, ErrReference) || errors.Is(err, ErrCandidatePinFork) {
		t.Fatal(out, changed, err)
	}
	next := old
	next.Sequence = 1
	next.Anchor = nextwire.RecordRef{Statement: nextwire.StatementID{7}, Object: nextwire.ObjectID{8}}
	receipt := &CandidatePinReceipt{proof: candidatePinSuccessor, value: next, prior: old}
	current.LocalGeneration = math.MaxUint64
	if out, changed, err := ApplyCandidatePin(current, receipt, math.MaxUint64); out != nil || changed || !errors.Is(err, ErrCandidatePinGeneration) {
		t.Fatal(out, changed, err)
	}
	if _, err := EncodeCandidatePinState(&CandidatePinState{}, 4096); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
}
