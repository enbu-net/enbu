package repository

import (
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
)

func TestNeedsEnrollmentOnlyForUnknownDeviceInExistingScope(t *testing.T) {
	t.Parallel()
	owner, _, signer := cutDevice(t, 1)
	denied, _, _ := cutDevice(t, 2)
	scope, unknownScope := artifact.ID{1}, artifact.ID{2}
	unknown := artifact.Digest{3}
	control := &Control{
		Workspace: artifact.ID{3},
		Parents:   []artifact.Digest{},
		Members:   []Principal{owner, denied},
		Policy:    policy.DefaultSource(),
		Grants:    []artifact.Digest{},
		Bindings: []Binding{
			{Device: owner.Device, Role: "admin"},
			{Device: owner.Device, Role: "viewer", Scope: &scope},
			{Device: denied.Device, Role: "member"},
		},
		Spaces: []Space{{Scope: scope, Keys: artifact.Digest{1}, Labels: map[string]string{"restricted": ""}}},
	}
	slices.SortFunc(control.Members, func(a, b Principal) int { return artifact.CompareDigest(a.Device, b.Device) })
	slices.SortFunc(control.Bindings, compareBinding)
	frame, genesis, err := control.Sign(signer)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := VerifyControl(t.Context(), frame, genesis, genesis, nil)
	if err != nil {
		t.Fatal(err)
	}
	controls := &Controls{Head: verified}
	if !controls.canRead(scope, owner.Device) || controls.canRead(scope, denied.Device) {
		t.Fatal("fixture must allow the owner and deny the enrolled device")
	}
	if !verified.NeedsEnrollment(scope, unknown) {
		t.Fatal("unknown device should need enrollment in a known scope")
	}
	if verified.NeedsEnrollment(scope, denied.Device) {
		t.Fatal("enrolled device denied by policy should not be asked to enroll")
	}
	if verified.NeedsEnrollment(unknownScope, unknown) {
		t.Fatal("unknown scope should not be reported as missing membership")
	}
}
