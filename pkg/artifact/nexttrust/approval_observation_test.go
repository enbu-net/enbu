package nexttrust_test

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestSuppliedApprovalClassification(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	p, _ := layoutPerson(t, 1, d[0], "A")
	baseline := p.Devices[0].Approval
	assert := func(person *nextwire.RosterPerson, device nextwire.DeviceID, right nextwire.RosterRight, token *nextwire.ApprovalID, want nexttrust.ApprovalObservation) {
		t.Helper()
		people := []nextwire.RosterPerson{}
		if person != nil {
			people = append(people, *person)
		}
		wire, err := nextwire.EncodeRosterPage(people, limit)
		if err != nil {
			t.Fatal(err)
		}
		got, err := nexttrust.ObserveSuppliedApproval(wire, device, right, token, limit)
		if err != nil || got != want {
			t.Fatalf("got %v, %v want %v", got, err, want)
		}
	}
	assert(nil, d[0].id, nextwire.ReadRight, &baseline, nexttrust.DeviceAbsentFromSuppliedPage)
	assert(&p, d[1].id, nextwire.ReadRight, &baseline, nexttrust.DeviceAbsentFromSuppliedPage)
	assert(&p, d[0].id, nextwire.ReadRight, &baseline, nexttrust.ApprovalUnchanged)
	assert(&p, d[0].id, nextwire.WriteRight, &baseline, nexttrust.RightAbsent)
	assert(&p, d[0].id, nextwire.ReadRight, nil, nexttrust.BaselineUnknown)
	leaf := p.Leaf
	p.Leaf = nil
	p.Devices[0].State = nextwire.SuspendedDevice
	p.Devices[0].Approval[0] ^= 1
	assert(&p, d[0].id, nextwire.ReadRight, &baseline, nexttrust.DeviceSuspended)
	assert(&p, d[0].id, nextwire.WriteRight, &baseline, nexttrust.DeviceSuspended)
	p.Devices[0].State = nextwire.ActiveDevice
	p.Leaf = leaf
	assert(&p, d[0].id, nextwire.ReadRight, &baseline, nexttrust.ApprovalChanged)
	assert(&p, d[0].id, nextwire.WriteRight, &baseline, nexttrust.RightAbsent)
	p.Rights = append(p.Rights, nextwire.WriteRight)
	assert(&p, d[0].id, nextwire.WriteRight, &baseline, nexttrust.ApprovalChanged)
	assert(&p, d[0].id, nextwire.WriteRight, nil, nexttrust.BaselineUnknown)
	p.Devices[0].Approval = baseline
	assert(&p, d[0].id, nextwire.WriteRight, &baseline, nexttrust.ApprovalUnchanged)
	// A real zero token is distinct from a missing baseline.
	p.Devices[0].Approval = nextwire.ApprovalID{}
	var zero nextwire.ApprovalID
	assert(&p, d[0].id, nextwire.ReadRight, &zero, nexttrust.ApprovalUnchanged)
	assert(&p, d[0].id, nextwire.ReadRight, nil, nexttrust.BaselineUnknown)
}

func TestSuppliedApprovalRejectsMalformedInputs(t *testing.T) {
	t.Parallel()
	if state, err := nexttrust.ObserveSuppliedApproval([]byte{0xf6}, nextwire.DeviceID{}, nextwire.ReadRight, nil, limit); state != nexttrust.ApprovalUnknown || !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(state, err)
	}
	if state, err := nexttrust.ObserveSuppliedApproval([]byte{0x80}, nextwire.DeviceID{}, "admin", nil, limit); state != nexttrust.ApprovalUnknown || !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(state, err)
	}
}
