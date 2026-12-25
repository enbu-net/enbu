package nexttrust

import (
	"crypto/sha512"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestCandidateDeviceSelectionExactCanonicalBinding(t *testing.T) {
	t.Parallel()
	ref := nextwire.RecordRef{Statement: nextwire.StatementID{1}, Object: nextwire.ObjectID{2}}
	prior := CandidatePinValue{Workspace: nextwire.WorkspaceID{1}, Scope: nextwire.ScopeID{3}, Device: nextwire.DeviceID{4}, Root: ref, Grant: ref, Anchor: ref, Term: 1, Sequence: 1}
	in := &candidateScaleAdmissionIntent{approval: CandidateReaderApproval{Join: CandidateFixtureLocator{Owner: ref}, ExpectedDevice: nextwire.DeviceID{5}, ExpectedNonce: artifact.ID{6}, Name: "display only"}, slot: 7, person: nextwire.PersonID{8}, existing: &candidateDeviceAdmissionSelection{device: nextwire.DeviceID{9}, approval: nextwire.ApprovalID{10}}}
	sel, err := candidateDeviceSelectionDigest(in, &prior)
	if err != nil {
		t.Fatal(err)
	}
	// Independently assemble the exact ordered transcript. The label is
	// deliberately not an authorization field; empty Commit set has one canonical representation.
	raw, err := artifact.EncodeBounded([]any{"enbu.next.same-person.selection.v1", prior, in.person, in.slot, in.existing.device, in.existing.approval, in.approval.Join, in.approval.ExpectedDevice, in.approval.ExpectedNonce, []CandidateFixtureLocator{}}, 4096)
	if err != nil || sha512.Sum384(raw) != sel {
		t.Fatal("transcript mismatch", err)
	}
	p := &CandidateIssuance{body: candidateIssuanceBody{Kind: candidateScaleDeviceIssuanceKind, Version: 4, Prior: prior}, selection: sel}
	if err := candidateCheckPendingSelection(in, &prior, p); err != nil {
		t.Fatal(err)
	}
	other := *in
	other.approval.Name = "changed display"
	other.commits = []CandidateFixtureLocator{}
	if err := candidateCheckPendingSelection(&other, &prior, p); err != nil {
		t.Fatal("display-only or empty representation affected selection", err)
	}
	cases := []func(*candidateScaleAdmissionIntent){
		func(in *candidateScaleAdmissionIntent) {
			in.existing = &candidateDeviceAdmissionSelection{device: nextwire.DeviceID{11}, approval: nextwire.ApprovalID{12}}
		},
		func(in *candidateScaleAdmissionIntent) { in.person[0] ^= 1 },
		func(in *candidateScaleAdmissionIntent) { in.slot++ },
		func(in *candidateScaleAdmissionIntent) { in.approval.ExpectedNonce[0] ^= 1 },
		func(in *candidateScaleAdmissionIntent) { in.approval.ExpectedDevice[0] ^= 1 },
		func(in *candidateScaleAdmissionIntent) { in.approval.Join.Owner.Object[0] ^= 1 },
		func(in *candidateScaleAdmissionIntent) { in.commits = []CandidateFixtureLocator{{Owner: ref}} },
	}
	for i, change := range cases {
		other := *in
		change(&other)
		if err := candidateCheckPendingSelection(&other, &prior, p); !errors.Is(err, ErrCandidateIssuanceConflict) {
			t.Fatal(i, err)
		}
	}
	changedPrior := prior
	changedPrior.Sequence++
	if err := candidateCheckPendingSelection(in, &changedPrior, p); !errors.Is(err, ErrCandidateIssuanceConflict) {
		t.Fatal("prior mismatch", err)
	}
	other = *in
	other.existing = nil
	if err := candidateCheckPendingSelection(&other, &prior, p); !errors.Is(err, ErrCandidateIssuanceConflict) {
		t.Fatal("v4 as v3", err)
	}
	p.body.Kind, p.body.Version = candidateScaleIssuanceKind, 3
	p.selection = candidateDeviceSelection{}
	if err := candidateCheckPendingSelection(in, &prior, p); !errors.Is(err, ErrCandidateIssuanceConflict) {
		t.Fatal("v3 as v4", err)
	}
}
