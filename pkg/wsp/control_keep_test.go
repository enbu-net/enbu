package wsp

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/opencontainers/go-digest"
)

// resolveKeeping signs a resolution of heads that keeps keep, listing what
// MergeKeeping returns, and verifies it.
func (d *testDAG) resolveKeeping(by actor, heads []*Verified, keep []digest.Digest, content Control) (*Verified, error) {
	d.t.Helper()
	ds := make([]digest.Digest, len(heads))
	var h uint64
	for i, p := range heads {
		ds[i] = p.Digest
		h = max(h, p.Height)
	}
	sortDigests(ds)
	c := content
	c.Workspace, c.Parents, c.Height, c.Author, c.Kept = testWorkspace, ds, h+1, by.p.ID, keep
	blob, err := SignControl(&sortedHeads(heads)[0].Control, c, by.signer)
	if err != nil {
		return nil, err
	}
	v, err := VerifyChild(heads, blob, d.get)
	if err != nil {
		return nil, err
	}
	d.m[v.Digest], d.blobs[v.Digest] = v, blob
	return v, nil
}

// lateFork builds the retaliation the model found: alice removes bob, and bob,
// removed, forks from the older Control to remove alice. carol is an admin of
// both heads.
func lateFork(t *testing.T) (d *testDAG, alice, bob, carol actor, removal, forked *Verified) {
	t.Helper()
	alice, bob, carol = newActor(t, true), newActor(t, true), newActor(t, true)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p, carol.p)
	removal = d.child(base, alice, alice.p, carol.p)
	forked = d.child(base, bob, bob.p, carol.p)
	return d, alice, bob, carol, removal, forked
}

// The plain merge discards both branches and takes alice out too; a device
// that accepted alice's removal of bob first keeps that branch.
func TestMergeKeepingKeepsTheBranchAcceptedFirst(t *testing.T) {
	t.Parallel()
	d, alice, _, carol, removal, forked := lateFork(t)
	heads := sortedHeads([]*Verified{removal, forked})
	got, err := d.merge(removal, forked)
	requireMerge(t, got, err, carol.p)

	kept, err := MergeKeeping(heads, d.get, []digest.Digest{removal.Digest})
	requireMerge(t, peopleOf(kept), err, alice.p, carol.p)
	if _, err := d.resolveKeeping(carol, heads, []digest.Digest{removal.Digest}, kept); err != nil {
		t.Fatalf("the resolution keeping alice's branch does not verify: %v", err)
	}
	// Keeping a branch must be declared: the same content without Kept, or
	// the plain merge with Kept, is refused.
	if _, err := d.resolveKeeping(carol, heads, nil, kept); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an undeclared keep: %v", err)
	}
	plain, err := Merge(heads, d.get)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.resolveKeeping(carol, heads, []digest.Digest{removal.Digest}, plain); !errors.Is(err, ErrInvalid) {
		t.Fatalf("the plain merge declared as keeping: %v", err)
	}
	if _, err := d.resolveKeeping(carol, heads, nil, plain); err != nil {
		t.Fatalf("the plain merge does not verify: %v", err)
	}
}

// Only heads the merge discards can be kept, so a merge has one encoding.
func TestMergeKeepingRefusesHeadsItWouldNotDiscard(t *testing.T) {
	t.Parallel()
	alice, bob, carol, dave := newActor(t, true), newActor(t, true), newActor(t, false), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	a := d.child(base, alice, alice.p, bob.p, carol.p)
	b := d.child(base, bob, alice.p, bob.p, dave.p)
	heads := sortedHeads([]*Verified{a, b})
	if _, err := MergeKeeping(heads, d.get, []digest.Digest{a.Digest}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("keeping a standing branch: %v", err)
	}
	if _, err := MergeKeeping(heads, d.get, []digest.Digest{base.Digest}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("keeping a Control that is not a head: %v", err)
	}
}

// Keeping takes the union only: when that leaves nobody to change the
// policy, it fails instead of falling back to the intersection.
func TestMergeKeepingFailsWhenTheUnionDoesNotDecide(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, true)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	a := d.child(base, alice, alice.p)
	b := d.child(base, bob, bob.p)
	heads := sortedHeads([]*Verified{a, b})
	if _, err := MergeKeeping(heads, d.get, []digest.Digest{a.Digest, b.Digest}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("keeping both sides of a mutual removal: %v", err)
	}
}

func TestControlValidatesKept(t *testing.T) {
	t.Parallel()
	d, _, _, carol, removal, forked := lateFork(t)
	heads := sortedHeads([]*Verified{removal, forked})
	kept, err := MergeKeeping(heads, d.get, []digest.Digest{removal.Digest})
	if err != nil {
		t.Fatal(err)
	}
	c := kept
	c.Workspace, c.Parents, c.Height, c.Author = testWorkspace, []digest.Digest{heads[0].Digest, heads[1].Digest}, 9, carol.p.ID
	for name, k := range map[string][]digest.Digest{
		"not a parent": {removal.Parents[0]},
		"every parent": c.Parents,
		"unsorted":     {c.Parents[1], c.Parents[0]},
		"repeated":     {removal.Digest, removal.Digest},
	} {
		c.Kept = k
		if err := c.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("kept %s: %v", name, err)
		}
	}
	single := removal.Control
	single.Kept = []digest.Digest{removal.Parents[0]}
	single.Parents = removal.Parents
	if err := single.Validate(); !errors.Is(err, ErrInvalid) {
		t.Errorf("kept on a change: %v", err)
	}
}

func viewOf(d *testDAG, heads ...*Verified) *ControlView {
	return &ControlView{Workspace: testWorkspace, Heads: sortedHeads(heads), verified: d.m}
}

func TestKeepAcceptedKeepsOnlyTheBranchSeenFirst(t *testing.T) {
	t.Parallel()
	d, _, _, _, removal, forked := lateFork(t)
	view := viewOf(d, removal, forked)
	if got := view.KeepAccepted([]digest.Digest{removal.Digest}); !slices.Equal(got, []digest.Digest{removal.Digest}) {
		t.Errorf("after accepting the removal: %v", got)
	}
	if got := view.KeepAccepted([]digest.Digest{forked.Digest}); !slices.Equal(got, []digest.Digest{forked.Digest}) {
		t.Errorf("after accepting the fork: %v", got)
	}
	for name, cp := range map[string][]digest.Digest{
		"nothing accepted": nil,
		"only the base":    removal.Parents,
		"both branches":    {removal.Digest, forked.Digest},
	} {
		if got := view.KeepAccepted(cp); got != nil {
			t.Errorf("%s: kept %v", name, got)
		}
	}
	// A standing branch is never kept.
	alice, bob, carol, dave := newActor(t, true), newActor(t, true), newActor(t, false), newActor(t, false)
	d2, genesis := newDAG(t, alice)
	base := d2.child(genesis, alice, alice.p, bob.p)
	a := d2.child(base, alice, alice.p, bob.p, carol.p)
	b := d2.child(base, bob, alice.p, bob.p, dave.p)
	if got := viewOf(d2, a, b).KeepAccepted([]digest.Digest{a.Digest}); got != nil {
		t.Errorf("a standing branch was kept: %v", got)
	}
}

// With one discarded branch the standing ones decide: a device that accepted
// the change of the admin removed concurrently keeps nothing, so the removal
// wins on every device alike.
func TestKeepAcceptedKeepsNothingBesideAStandingBranch(t *testing.T) {
	t.Parallel()
	alice, bob, carol, dave := newActor(t, true), newActor(t, true), newActor(t, true), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p, carol.p)
	removal := d.child(base, alice, alice.p, carol.p)
	added := d.child(base, bob, alice.p, bob.p, carol.p, dave.p)
	view := viewOf(d, removal, added)
	for name, cp := range map[string][]digest.Digest{
		"the removed admin's change": {added.Digest},
		"the removal":                {removal.Digest},
		"both":                       {removal.Digest, added.Digest},
	} {
		if got := view.KeepAccepted(cp); got != nil {
			t.Errorf("after accepting %s: kept %v", name, got)
		}
	}
	merged, err := d.merge(removal, added)
	requireMerge(t, merged, err, alice.p, carol.p)
}

func TestUnjoinable(t *testing.T) {
	t.Parallel()
	d, _, _, _, removal, forked := lateFork(t)
	if unjoinable, err := viewOf(d, removal, forked).Unjoinable(); err != nil || unjoinable {
		t.Error("carol may join both heads")
	}
	if unjoinable, err := viewOf(d, removal).Unjoinable(); err != nil || unjoinable {
		t.Error("a view with one head is unjoinable")
	}
	alice, bob := newActor(t, true), newActor(t, true)
	d2, genesis := newDAG(t, alice)
	base := d2.child(genesis, alice, alice.p, bob.p)
	view := viewOf(d2, d2.child(base, alice, alice.p), d2.child(base, bob, bob.p))
	if unjoinable, err := view.Unjoinable(); err != nil || !unjoinable {
		t.Error("two admins removing each other can be joined")
	}
	var fork *ForkError
	if _, err := view.Head(); !errors.As(err, &fork) || !fork.Unjoinable {
		t.Errorf("head of an unjoinable view: %v", err)
	}
}

// ResolveFork publishes a resolution keeping what it is told to keep, and the
// plain merge when keeping does not decide.
func TestResolveForkKeepsTheAcceptedBranch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, alice, genesis := workspace(t)
	bob, carol := newActor(t, true), newActor(t, true)
	addMember(t, store, genesis, alice, bob)
	addMember(t, store, genesis, alice, carol)
	before := load(t, store, genesis)
	removal, err := UpdateControl(ctx, store, before, alice.signer, func(c *Control) error {
		keepOnly(c, alice.p, carol.p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateControl(ctx, store, before, bob.signer, func(c *Control) error {
		keepOnly(c, bob.p, carol.p)
		return nil
	}); !errors.Is(err, ErrControlFork) {
		t.Fatalf("the late fork: %v", err)
	}
	view := load(t, store, genesis)
	keep := view.KeepAccepted([]digest.Digest{removal.Digest})
	resolved, err := ResolveFork(ctx, store, view, carol.signer, keep)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(resolved.Kept, []digest.Digest{removal.Digest}) {
		t.Fatalf("kept %v", resolved.Kept)
	}
	if _, ok := resolved.Principal(alice.p.ID); !ok {
		t.Fatal("the removed admin took its remover out")
	}
	if _, ok := resolved.Principal(bob.p.ID); ok {
		t.Fatal("the removed admin came back")
	}
	head, err := load(t, store, genesis).Head()
	if err != nil || head.Digest != resolved.Digest {
		t.Fatalf("head after resolution: %v %v", head, err)
	}
}

// A removal on a branch the resolution discarded removed nobody: alice removes
// bob, bob forks from the older Control to remove carol, and carol's
// membership stays unbroken through the plain merge, while the history of
// bob's own branch does not count at all.
func TestADiscardedBranchBreaksNoMembership(t *testing.T) {
	t.Parallel()
	alice, bob, carol := newActor(t, true), newActor(t, true), newActor(t, true)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p, carol.p)
	removal := d.child(base, alice, alice.p, carol.p)
	forked := d.child(base, bob, alice.p, bob.p)
	got, err := d.merge(removal, forked)
	requireMerge(t, got, err, alice.p, carol.p)
	resolved, err := d.resolve(alice, []*Verified{removal, forked}, got...)
	if err != nil {
		t.Fatal(err)
	}
	view := viewOf(d, resolved)
	if !view.MembershipUnbroken(resolved.Digest, base.Digest, carol.p.ID) {
		t.Error("the discarded branch removed carol")
	}
	if view.MembershipUnbroken(resolved.Digest, forked.Digest, bob.p.ID) {
		t.Error("the discarded branch counts")
	}
	if slices.ContainsFunc(view.Since(base.Digest, resolved.Digest), func(c *Verified) bool { return c.Digest == forked.Digest }) {
		t.Error("Since lists a Control of the discarded branch")
	}
	// Without the resolution, the fork's own head still sees its history.
	if !viewOf(d, forked).MembershipUnbroken(forked.Digest, base.Digest, bob.p.ID) {
		t.Error("bob's branch alone breaks bob's membership")
	}
}

// When the union of the standing branches does not decide, the join keeps
// what the standing heads and the base keep, so a discarded branch still
// removes nobody. alice lifts prod's label and removes carol, alice also
// adds erin, whom the union would let read prod though no head does, and
// carol, removed, forks to remove bob: bob stays.
func TestMergeFallbackIgnoresADiscardedBranch(t *testing.T) {
	t.Parallel()
	alice, bob, carol, erin := newActor(t, true), newActor(t, false), newActor(t, true), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p, carol.p)
	withProd := d.mustChange(base, alice, restrictedProd(alice))
	lifted := d.mustChange(withProd, alice, func(c *Control) {
		c.RemovePrincipal(carol.p.ID)
		c.SetLabels(prod, nil)
	})
	added := d.mustChange(withProd, alice, func(c *Control) { admit(c, erin.p) })
	forked := d.mustChange(withProd, carol, func(c *Control) { c.RemovePrincipal(bob.p.ID) })
	heads := sortedHeads([]*Verified{lifted, added, forked})
	merged, err := Merge(heads, d.get)
	requireMerge(t, peopleOf(merged), err, alice.p, bob.p)
	resolved, err := d.resolveKeeping(alice, heads, nil, merged)
	if err != nil {
		t.Fatalf("the merge does not verify: %v", err)
	}
	if !viewOf(d, resolved).MembershipUnbroken(resolved.Digest, withProd.Digest, bob.p.ID) {
		t.Error("the discarded branch broke bob's membership")
	}
}
