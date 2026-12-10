package wsp

import (
	"testing"

	"github.com/opencontainers/go-digest"
)

// twoSuccessors returns two successors, smaller sorting first by genesis.
func twoSuccessors() (smaller, larger Successor) {
	a := Successor{Genesis: digest.SHA384.FromString("a"), Storage: "s3://bucket/a", Pending: true}
	b := Successor{Genesis: digest.SHA384.FromString("b"), Storage: "s3://bucket/b", Pending: true}
	if b.Genesis < a.Genesis {
		return b, a
	}
	return a, b
}

func naming(s Successor) func(*Control) {
	return func(c *Control) { c.Successor = &s }
}

func carriedNaming(s Successor) Successor {
	s.Pending = false
	return s
}

// resolveAll signs and verifies the resolution of heads that Merge returns.
func (d *testDAG) resolveAll(by actor, heads ...*Verified) *Verified {
	d.t.Helper()
	merged, err := Merge(sortedHeads(heads), d.get)
	if err != nil {
		d.t.Fatal(err)
	}
	v, err := d.resolveKeeping(by, heads, nil, merged)
	if err != nil {
		d.t.Fatal(err)
	}
	return v
}

func requireSuccessor(t *testing.T, name string, got *Successor, want Successor) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("%s: the merge names %+v, want %+v", name, got, want)
	}
}

// A founder carried the workspace and devices followed; a pending naming of
// a smaller genesis that another admin published late, on the Control before
// either, must not win the join, or the followers are left behind.
func TestACarriedSuccessorBeatsALatePendingOne(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, true)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	smaller, larger := twoSuccessors()
	pending := d.mustChange(base, bob, naming(larger))
	followed := d.mustChange(pending, bob, naming(carriedNaming(larger)))
	late := d.mustChange(base, alice, naming(smaller))
	merged, err := Merge(sortedHeads([]*Verified{followed, late}), d.get)
	if err != nil {
		t.Fatal(err)
	}
	requireSuccessor(t, "carried and late pending", merged.Successor, carriedNaming(larger))
}

// A join chose one pending successor over another; the founder of the one
// it passed over, still holding its own pending Control, names it carried
// there. Every later join keeps choosing against it, so no device follows
// it after others followed the first.
func TestASuccessorAJoinPassedOverStaysPassedOver(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, true)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	smaller, larger := twoSuccessors()
	bobPending := d.mustChange(base, bob, naming(larger))
	alicePending := d.mustChange(base, alice, naming(smaller))
	joined := d.resolveAll(alice, bobPending, alicePending)
	requireSuccessor(t, "two pending", joined.Successor, smaller)
	stale := d.mustChange(bobPending, bob, naming(carriedNaming(larger)))
	merged, err := Merge(sortedHeads([]*Verified{joined, stale}), d.get)
	if err != nil {
		t.Fatal(err)
	}
	requireSuccessor(t, "a passed-over successor carried late", merged.Successor, smaller)
	// Once the first is carried and followed, a join with the stale branch
	// still names it.
	followed := d.mustChange(joined, alice, naming(carriedNaming(smaller)))
	merged, err = Merge(sortedHeads([]*Verified{followed, stale}), d.get)
	if err != nil {
		t.Fatal(err)
	}
	requireSuccessor(t, "followed and passed over", merged.Successor, carriedNaming(smaller))
}
