package nexttrust_test

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func emergencyFirst(t *testing.T, r *nexttrust.RootProof, prev *nexttrust.GrantProof, scope nextwire.ScopeID, term uint64, authority testDevice, digest nextwire.MembershipDigest, signers ...testDevice) *nexttrust.AnchorProof {
	t.Helper()
	g := &nextwire.Grant{Workspace: r.Workspace(), Scope: scope, Root: r.Ref(), Term: term, Authority: authority.id, Membership: &digest}
	if prev != nil {
		ref := prev.Ref()
		g.Previous = &ref
	}
	body, _, err := nextwire.EncodeGrantBody(g, limit)
	if err != nil {
		t.Fatal(err)
	}
	wire, ref := signed(t, nextwire.GrantStatement, body, signers...)
	proof, err := nexttrust.CheckGrant(r, prev, ref, wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	a := &nextwire.Anchor{Workspace: r.Workspace(), Scope: scope, Grant: proof.Ref(), Keys: nextwire.KeysHead{Root: r.Ref(), Recovery: []nextwire.RecoverySeal{}, Skips: []nextwire.RecordRef{}}}
	body, _, err = nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	return anchor(t, proof, body, authority)
}

func TestEmergencyCommitmentBoundToFirstGrant(t *testing.T) {
	t.Parallel()
	d := devices(t, 3)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[2], true)}, d[0])
	leaf := uint64(0)
	p := nextwire.RosterPerson{ID: nextwire.PersonID{1}, Name: "A", Rights: []nextwire.RosterRight{nextwire.ReadRight}, Leaf: &leaf,
		Devices: []nextwire.RosterDevice{{Device: d[1].id, Approval: nextwire.ApprovalID{1}, State: nextwire.ActiveDevice}}}
	page, err := nextwire.EncodeRosterPage([]nextwire.RosterPerson{p}, limit)
	if err != nil {
		t.Fatal(err)
	}
	pages := [][]byte{page}
	digest, err := nextwire.RosterCommitment(pages, limit, limit)
	if err != nil {
		t.Fatal(err)
	}
	initial := emergencyFirst(t, r, nil, nextwire.ScopeID{1}, 1, d[1], digest, d[0])
	proof, err := nexttrust.CheckEmergencyMembership(nil, initial, pages, limit, limit)
	if err != nil || proof.ReviewRequired() {
		t.Fatal(proof, err)
	}
	if _, err := nexttrust.CheckEmergencyMembership(nil, initial, nil, limit, limit); !errors.Is(err, nexttrust.ErrMembershipCommitment) {
		t.Fatal(err)
	}
	p.Devices[0].Approval[0] ^= 1
	changed, err := nextwire.EncodeRosterPage([]nextwire.RosterPerson{p}, limit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nexttrust.CheckEmergencyMembership(nil, initial, [][]byte{changed}, limit, limit); !errors.Is(err, nexttrust.ErrMembershipCommitment) {
		t.Fatal(err)
	}
	g := grant(t, r, nil, 1, d[1], d[0])
	pin := anchor(t, g, anchorBody(t, r, g, 0, nil, []nextwire.RecordRef{}), d[1])
	recovery := emergencyFirst(t, r, g, nextwire.ScopeID{1}, 2, d[1], digest, d[2])
	proof, err = nexttrust.CheckEmergencyMembership(pin, recovery, pages, limit, limit)
	if err != nil || !proof.ReviewRequired() {
		t.Fatal(proof, err)
	}
	// A valid earlier term in another scope cannot be the starting pin.
	otherScope := emergencyFirst(t, r, nil, nextwire.ScopeID{2}, 1, d[1], digest, d[0])
	if _, err := nexttrust.CheckEmergencyMembership(otherScope, recovery, pages, limit, limit); !errors.Is(err, nexttrust.ErrLink) {
		t.Fatal(err)
	}
	if _, err := nexttrust.CheckEmergencyMembership(recovery, recovery, pages, limit, limit); !errors.Is(err, nexttrust.ErrLink) {
		t.Fatal(err)
	}
	if _, err := nexttrust.CheckEmergencyMembership(pin, initial, pages, limit, limit); !errors.Is(err, nexttrust.ErrLink) {
		t.Fatal(err)
	}
	normal := normalGrant(t, r, g, 3, d[1], pin, d[0])
	first := normalFirst(t, r, normal, d[1], pin)
	if _, err := nexttrust.CheckEmergencyMembership(pin, first, pages, limit, limit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	if !(&nexttrust.EmergencyMembershipProof{}).ReviewRequired() {
		t.Fatal("zero proof reported review cleared")
	}
}
