package wsp

import (
	"slices"
	"testing"

	"github.com/opencontainers/go-digest"
)

// A resolution discards a branch whose author another head removed. The
// branch changes nothing, but a device that stayed a member all along signed
// revisions naming its Controls while it was all that device knew: they are
// still that member's, or whoever can discard a branch could take every write
// made on it back.
func TestMembershipHoldsAcrossADiscardedBranch(t *testing.T) {
	t.Parallel()
	alice, bob, carol, dave, eve := newActor(t, true), newActor(t, true), newActor(t, true), newActor(t, false), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p, carol.p, dave.p)
	approval := d.child(base, alice, alice.p, bob.p, carol.p, dave.p, eve.p)
	removal := d.child(base, bob, bob.p, carol.p, dave.p)
	heads := []*Verified{approval, removal}
	resolved, err := d.resolve(carol, heads, bob.p, carol.p, dave.p)
	if err != nil {
		t.Fatal(err)
	}
	view := viewOf(d, resolved)
	if got := view.countedParents(resolved); slices.Contains(got, approval.Digest) {
		t.Fatalf("the branch of the removed admin counts: %v", got)
	}
	for name, tc := range map[string]struct {
		device actor
		from   digest.Digest
		want   bool
	}{
		"a member who signed on the discarded branch": {dave, approval.Digest, true},
		"the same member on the standing branch":      {dave, removal.Digest, true},
		"the admin the other head removed":            {alice, approval.Digest, false},
		"a device only the discarded branch approved": {eve, approval.Digest, false},
	} {
		if got := view.MembershipUnbroken(resolved.Digest, tc.from, tc.device.p.ID); got != tc.want {
			t.Errorf("%s: unbroken %v, want %v", name, got, tc.want)
		}
	}
	// A Control the head does not descend from is still no membership.
	stray := d.child(base, carol, alice.p, bob.p, carol.p)
	if view.MembershipUnbroken(resolved.Digest, stray.Digest, carol.p.ID) {
		t.Error("membership since a Control outside the head's history")
	}
	// Nor is there a history since it: a Control on another branch says
	// nothing about what held from one it does not follow.
	if got := view.Since(stray.Digest, resolved.Digest); got != nil {
		t.Errorf("%d Controls since a Control outside the head's history", len(got))
	}
	if got := view.Since(approval.Digest, base.Digest); got != nil {
		t.Errorf("%d Controls from a Control to one before it", len(got))
	}
	// The discarded branch is in the head's history, though it does not count.
	if got := view.Since(approval.Digest, resolved.Digest); len(got) == 0 || slices.ContainsFunc(got[1:], func(c *Verified) bool { return c.Digest == approval.Digest }) {
		t.Errorf("since a Control on the discarded branch: %d Controls", len(got))
	}
}

// rename signs and verifies a successor of parent that names device name.
func (d *testDAG) rename(parent *Verified, by, device actor, name string) *Verified {
	d.t.Helper()
	c := parent.Control
	c.Parents, c.Height, c.Author = []digest.Digest{parent.Digest}, parent.Height+1, by.p.ID
	c.Principals = slices.Clone(parent.Principals)
	for i := range c.Principals {
		if c.Principals[i].ID == device.p.ID {
			c.Principals[i].Name = name
		}
	}
	blob, err := SignControl(&parent.Control, c, by.signer)
	if err != nil {
		d.t.Fatal(err)
	}
	v, err := VerifyChild([]*Verified{parent}, blob, d.get)
	if err != nil {
		d.t.Fatal(err)
	}
	d.m[v.Digest], d.blobs[v.Digest] = v, blob
	return v
}

// A name an admin gave on one branch survives the join with a branch that
// left it alone; two different names join to the smaller, on every device.
func TestMergeKeepsARename(t *testing.T) {
	t.Parallel()
	alice, bob, carol, dave := newActor(t, true), newActor(t, true), newActor(t, false), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p, carol.p)
	renamed := d.rename(base, alice, carol, "carol's laptop")
	other := d.child(base, bob, alice.p, bob.p, carol.p, dave.p)
	nameOf := func(heads ...*Verified) string {
		t.Helper()
		merged, err := Merge(sortedHeads(heads), d.get)
		if err != nil {
			t.Fatal(err)
		}
		p, _ := merged.Principal(carol.p.ID)
		return p.Name
	}
	if got := nameOf(renamed, other); got != "carol's laptop" {
		t.Errorf("the join named carol %q", got)
	}
	again := d.rename(base, bob, carol, "a laptop")
	if got := nameOf(renamed, again); got != "a laptop" {
		t.Errorf("two renames joined to %q", got)
	}
}
