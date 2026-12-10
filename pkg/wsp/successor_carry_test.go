package wsp

import (
	"errors"
	"slices"
	"testing"

	"github.com/opencontainers/go-digest"
)

// foundedFrom is a new DAG whose genesis alice founded from c.
func foundedFrom(t *testing.T, alice actor, c *Control) (*testDAG, *Verified) {
	t.Helper()
	blob, d, err := NewGenesisFrom(c, "s3://bucket/next", alice.signer)
	if err != nil {
		t.Fatal(err)
	}
	g, err := VerifyGenesis(testWorkspace, blob, d)
	if err != nil {
		t.Fatal(err)
	}
	return &testDAG{t: t, m: map[digest.Digest]*Verified{d: g}, blobs: map[digest.Digest][]byte{d: blob}}, g
}

func founded(d *testDAG, genesis *Verified, heads ...*Verified) *ControlView {
	v := viewOf(d, heads...)
	v.Genesis = genesis.Digest
	return v
}

// A removal that raced the founding is carried over, and only once carried
// does a device follow to a genesis that still lists the removed member.
func TestARemovalRacingAFoundingIsCarriedBeforeFollowing(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	old, genesis := newDAG(t, alice)
	base := old.child(genesis, alice, alice.p, bob.p)
	removal := old.child(base, alice, alice.p)
	was := viewOf(old, removal)
	next, g := foundedFrom(t, alice, &base.Control)
	if err := founded(next, g, g).CheckSuccessor(was, &removal.Control); !errors.Is(err, ErrInvalid) {
		t.Fatalf("following before the removal is carried: %v", err)
	}
	c := g.Control
	founded(next, g, g).CarryChanges(&g.Control, &removal.Control, &c)
	if slices.ContainsFunc(c.Principals, func(p Principal) bool { return p.ID == bob.p.ID }) {
		t.Fatal("the carried change still lists bob")
	}
	carried := next.child(g, alice, alice.p)
	if err := founded(next, g, carried).CheckSuccessor(was, &removal.Control); err != nil {
		t.Fatalf("following once the removal is carried: %v", err)
	}
	c = carried.Control
	readded := next.child(carried, alice, alice.p, bob.p)
	founded(next, g, readded).CarryChanges(&g.Control, &removal.Control, &c)
	if len(c.Principals) != 1 {
		t.Fatalf("carrying again undoes nothing it already carried: %+v", c.Principals)
	}
}

// A genesis listing anyone the old workspace never listed is refused, however
// its DAG goes on: its founder made the member up.
func TestCheckSuccessorRefusesAGenesisFoundedFromNothing(t *testing.T) {
	t.Parallel()
	alice, bob, carol := newActor(t, true), newActor(t, false), newActor(t, false)
	old, genesis := newDAG(t, alice)
	head := old.child(genesis, alice, alice.p, bob.p)
	made := canonicalOf(withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p, bob.p, carol.p))
	next, g := foundedFrom(t, alice, &made)
	dropped := next.child(g, alice, alice.p, bob.p)
	if err := founded(next, g, dropped).CheckSuccessor(viewOf(old, head), &head.Control); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a genesis founded from no Control: %v", err)
	}
}
