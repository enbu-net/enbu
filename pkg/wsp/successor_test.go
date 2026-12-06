package wsp

import (
	"errors"
	"slices"
	"testing"

	"github.com/opencontainers/go-digest"
)

// A successor is inherited, stored only when it changes, never cleared, and
// needs the right to change the policy.
func TestASuccessorIsInheritedAndNeedsPolicyChange(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	base := canonicalOf(withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p, bob.p))
	next := base
	next.Parents, next.Height = []digest.Digest{digest.SHA384.FromString("p")}, 1
	next.Successor = &Successor{Genesis: digest.SHA384.FromString("g"), Storage: "s3://bucket/next"}
	named, err := applyDiff(&base, &next)
	if err != nil || !sameSuccessor(named.Successor, next.Successor) {
		t.Fatalf("successor after the round trip = %+v, %v", named.Successor, err)
	}
	child := named
	child.Parents, child.Height = []digest.Digest{digest.SHA384.FromString("c")}, 2
	child.Bindings = append(slices.Clone(child.Bindings), Binding{Device: bob.p.ID, Role: "admin"})
	body := diffControl(&named, &child)
	if body.Successor != nil {
		t.Fatalf("an unchanged successor is stored again: %+v", body.Successor)
	}
	inherited, err := applyControl(&named, &body)
	if err != nil || !sameSuccessor(inherited.Successor, next.Successor) {
		t.Fatalf("a child lost the successor: %+v, %v", inherited.Successor, err)
	}
	body.Successor = named.Successor
	if _, err := applyControl(&named, &body); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a child naming its unchanged successor: %v", err)
	}
	for name, s := range map[string]*Successor{
		"no genesis": {Storage: "s3://bucket/next"},
		"no storage": {Genesis: digest.SHA384.FromString("g")},
		"SHA-256":    {Genesis: digest.SHA256.FromString("g"), Storage: "s3://bucket/next"},
	} {
		c := next
		c.Successor = s
		if err := c.validateStructure(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}

	d, genesis := newDAG(t, alice)
	people := d.child(genesis, alice, alice.p, bob.p)
	successor := func(c *Control) {
		c.Successor = &Successor{Genesis: digest.SHA384.FromString("g"), Storage: "s3://bucket/next"}
	}
	if _, err := d.change(people, bob, successor); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a member naming a successor: %v", err)
	}
	if _, err := d.change(people, alice, successor); err != nil {
		t.Fatalf("an admin naming a successor: %v", err)
	}
}

// A merge of standing branches keeps a successor any of them named, the
// smallest when they disagree; a merge of discarded ones only the one every
// head names.
func TestASuccessorMerges(t *testing.T) {
	t.Parallel()
	alice := newActor(t, true)
	base := canonicalOf(withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p))
	a, b := base, base
	a.Successor = &Successor{Genesis: digest.SHA384.FromString("a"), Storage: "s3://bucket/a"}
	b.Successor = &Successor{Genesis: digest.SHA384.FromString("b"), Storage: "s3://bucket/b"}
	smaller := a.Successor
	if b.Successor.Genesis < a.Successor.Genesis {
		smaller = b.Successor
	}
	for name, tc := range map[string]struct {
		heads []Control
		want  *Successor
	}{
		"one branch names one": {[]Control{a, base}, a.Successor},
		"both name the same":   {[]Control{a, a}, a.Successor},
		"branches disagree":    {[]Control{a, b}, smaller},
		"neither names one":    {[]Control{base, base}, nil},
	} {
		if got := union(&base, tc.heads, nil).Successor; !sameSuccessor(got, tc.want) {
			t.Errorf("%s: union successor %+v, want %+v", name, got, tc.want)
		}
	}
	if got := intersection(&base, []Control{a, base}).Successor; got != nil {
		t.Errorf("intersection kept a successor one head named: %+v", got)
	}
	if got := intersection(&base, []Control{a, a}).Successor; !sameSuccessor(got, a.Successor) {
		t.Errorf("intersection dropped a successor every head named: %+v", got)
	}
}

// The genesis of a workspace founded again lists what the Control did and
// the storage it lives in, with no history or successor, and verifies.
func TestNewGenesisFromCopiesTheRoster(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	c := canonicalOf(withEnvs(withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p, bob.p), "secrets/dev"))
	c.Parents, c.Height, c.Storage = []digest.Digest{digest.SHA384.FromString("p")}, 7, "s3://bucket/old"
	c.Successor = &Successor{Genesis: digest.SHA384.FromString("g"), Storage: "s3://bucket/next"}
	blob, d, err := NewGenesisFrom(&c, "s3://bucket/next", alice.signer)
	if err != nil {
		t.Fatal(err)
	}
	g, err := VerifyGenesis(testWorkspace, blob, d)
	if err != nil {
		t.Fatal(err)
	}
	if !g.SameMembers(&c) || len(g.Envs) != 1 || g.Storage != "s3://bucket/next" || g.Successor != nil || g.Height != 0 || len(g.Parents) != 0 {
		t.Fatalf("genesis = %+v", g.Control)
	}
	if _, _, err := NewGenesisFrom(&c, "s3://bucket/next", bob.signer); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a member founding again: %v", err)
	}
}

func TestUsageNearLimit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		u    Usage
		near bool
	}{
		{Usage{Controls: 7999, MaxControls: 10000, Bytes: 1, MaxBytes: 100}, false},
		{Usage{Controls: 8000, MaxControls: 10000, Bytes: 1, MaxBytes: 100}, true},
		{Usage{Controls: 1, MaxControls: 10000, Bytes: 80, MaxBytes: 100}, true},
	} {
		if got := tc.u.NearLimit(); got != tc.near {
			t.Errorf("%+v near = %v", tc.u, got)
		}
	}
}

// Every merge of the same heads names the same successor, in whatever order
// the heads come, and only a successor some head named.
func TestASuccessorMergeIgnoresHeadOrder(t *testing.T) {
	t.Parallel()
	alice := newActor(t, true)
	base := canonicalOf(withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p))
	base.Successor = &Successor{Genesis: digest.SHA384.FromString("base"), Storage: "s3://bucket/base"}
	var heads []Control
	for _, name := range []string{"", "a", "b", "c"} {
		h := base
		if name != "" {
			h.Successor = &Successor{Genesis: digest.SHA384.FromString(name), Storage: "s3://bucket/" + name}
		}
		heads = append(heads, h)
	}
	var want *Successor
	permute(heads, func(order []Control) {
		got := union(&base, order, map[digest.Digest]bool{base.Successor.Genesis: true}).Successor
		if want == nil {
			want = got
		}
		if !sameSuccessor(got, want) {
			t.Fatalf("merging %d heads in another order named %+v, not %+v", len(order), got, want)
		}
	})
	if sameSuccessor(want, base.Successor) || !slices.ContainsFunc(heads, func(h Control) bool { return sameSuccessor(h.Successor, want) }) {
		t.Fatalf("the merge named %+v", want)
	}
}

// permute calls f with every order of cs.
func permute(cs []Control, f func([]Control)) {
	var rec func(int)
	rec = func(k int) {
		if k == len(cs) {
			f(slices.Clone(cs))
			return
		}
		for i := k; i < len(cs); i++ {
			cs[k], cs[i] = cs[i], cs[k]
			rec(k + 1)
			cs[k], cs[i] = cs[i], cs[k]
		}
	}
	rec(0)
}

// A genesis founded again may let nobody read what the Control it was
// founded from does not: neither a new reader of an environment nor a member
// that Control no longer lists.
func TestCheckSuccessorGenesisRefusesNewReaders(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	head := canonicalOf(withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p))
	if err := CheckSuccessorGenesis(&head, &head); err != nil {
		t.Fatalf("the same roster: %v", err)
	}
	if !FoundedFrom(&head, &head) {
		t.Fatal("a roster is not founded from itself")
	}
	revived := canonicalOf(withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p, bob.p))
	if err := CheckSuccessorGenesis(&head, &revived); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a genesis listing a member the head does not: %v", err)
	}
	if FoundedFrom(&revived, &head) {
		t.Fatal("a genesis with another member counts as founded from the head")
	}
	if err := CheckSuccessorGenesis(&revived, &head); err != nil {
		t.Fatalf("a genesis listing fewer members: %v", err)
	}
}

// A fork of a founding still carrying and the same founding carried merges to
// the carried one, whichever head comes first: the pending one would stop
// every write again.
func TestACarriedSuccessorWinsOverItsPendingNaming(t *testing.T) {
	t.Parallel()
	g := digest.SHA384.FromString("g")
	pending := &Successor{Genesis: g, Storage: "s3://bucket/next", Pending: true}
	carried := &Successor{Genesis: g, Storage: "s3://bucket/next"}
	for _, heads := range [][]Control{{{Successor: pending}, {Successor: carried}}, {{Successor: carried}, {Successor: pending}}} {
		if got := namedSuccessor(heads, nil); got == nil || got.Pending {
			t.Fatalf("merge names %+v", got)
		}
	}
	if !lessSuccessor(carried, pending) || lessSuccessor(pending, carried) {
		t.Fatal("a carried successor does not sort before its pending naming")
	}
}
