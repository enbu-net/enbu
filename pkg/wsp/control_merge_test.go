package wsp

import (
	"errors"
	"slices"
	"testing"

	"github.com/opencontainers/go-digest"
)

// testDAG builds verified Controls in memory.
type testDAG struct {
	t     *testing.T
	m     map[digest.Digest]*Verified
	blobs map[digest.Digest][]byte
}

func newDAG(t *testing.T, founder actor) (*testDAG, *Verified) {
	t.Helper()
	blob, d := genesisOf(t, founder)
	genesis, err := VerifyGenesis(testWorkspace, blob, d)
	if err != nil {
		t.Fatal(err)
	}
	dag := &testDAG{t: t, m: map[digest.Digest]*Verified{d: genesis}, blobs: map[digest.Digest][]byte{d: blob}}
	return dag, genesis
}

func (d *testDAG) get(x digest.Digest) (*Verified, bool) {
	v, ok := d.m[x]
	return v, ok
}

// child signs and verifies a successor of parent listing principals.
func (d *testDAG) child(parent *Verified, by actor, people ...person) *Verified {
	d.t.Helper()
	blob := nextOf(d.t, parent, by, people...)
	v, err := VerifyChild([]*Verified{parent}, blob, d.get)
	if err != nil {
		d.t.Fatal(err)
	}
	d.m[v.Digest], d.blobs[v.Digest] = v, blob
	return v
}

// resolve signs a resolution of heads listing principals and verifies it.
func (d *testDAG) resolve(by actor, heads []*Verified, people ...person) (*Verified, error) {
	d.t.Helper()
	ds := make([]digest.Digest, len(heads))
	var h uint64
	for i, p := range heads {
		ds[i] = p.Digest
		h = max(h, p.Height)
	}
	sortDigests(ds)
	merged, err := Merge(sortedHeads(heads), d.get)
	if err != nil {
		return nil, err
	}
	c := withPeople(Control{Workspace: testWorkspace, Parents: ds, Height: h + 1, Author: by.p.ID, Envs: merged.Envs, Compactions: merged.Compactions, Policy: merged.Policy}, people...)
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

func sortedHeads(heads []*Verified) []*Verified {
	heads = append([]*Verified(nil), heads...)
	sortVerified(heads)
	return heads
}

func (d *testDAG) merge(heads ...*Verified) ([]person, error) {
	c, err := Merge(sortedHeads(heads), d.get)
	if err != nil {
		return nil, err
	}
	return peopleOf(c), nil
}

func requireMerge(t *testing.T, got []person, err error, want ...person) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	w := peopleOf(canonicalOf(withPeople(Control{}, want...)))
	if !slices.EqualFunc(got, w, func(a, b person) bool {
		return a.Admin == b.Admin && samePrincipals([]Principal{a.Principal}, []Principal{b.Principal})
	}) {
		t.Fatalf("merged %v, want %v", ids(got), ids(w))
	}
}

func ids(ps []person) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.ID.Fingerprint()
		if p.Admin {
			out[i] += "(admin)"
		}
	}
	return out
}

func admin(p person) person {
	p.Admin = true
	return p
}

func member(p person) person {
	p.Admin = false
	return p
}

// Two admins approving different devices at once keep both. The intersection
// used to drop them both without telling anyone.
func TestMergeKeepsConcurrentApprovals(t *testing.T) {
	t.Parallel()
	alice, bob, carol, dave := newActor(t, true), newActor(t, true), newActor(t, false), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	a := d.child(base, alice, alice.p, bob.p, carol.p)
	b := d.child(base, bob, alice.p, bob.p, dave.p)
	got, err := d.merge(a, b)
	requireMerge(t, got, err, alice.p, bob.p, carol.p, dave.p)
	if _, err := d.resolve(bob, []*Verified{a, b}, got...); err != nil {
		t.Fatalf("the merge does not verify: %v", err)
	}
}

func TestMergeLetsARemovalAndADemotionWin(t *testing.T) {
	t.Parallel()
	alice, bob, carol, dave := newActor(t, true), newActor(t, true), newActor(t, true), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p, carol.p, dave.p)
	// alice removes dave and demotes carol; bob promotes dave.
	a := d.child(base, alice, alice.p, bob.p, member(carol.p))
	b := d.child(base, bob, alice.p, bob.p, carol.p, admin(dave.p))
	got, err := d.merge(a, b)
	requireMerge(t, got, err, alice.p, bob.p, member(carol.p))
}

func TestMergeKeepsAPromotionAndARecipientChange(t *testing.T) {
	t.Parallel()
	alice, bob, carol, other := newActor(t, true), newActor(t, true), newActor(t, false), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p, carol.p)
	upgraded := carol.p
	upgraded.Recipient = other.p.Recipient
	a := d.child(base, alice, alice.p, bob.p, admin(carol.p))
	b := d.child(base, bob, alice.p, bob.p, upgraded)
	got, err := d.merge(a, b)
	requireMerge(t, got, err, alice.p, bob.p, admin(upgraded))
}

// A principal two branches changed or added differently is left out; an
// admin approves it again.
func TestMergeLeavesOutConflictingChanges(t *testing.T) {
	t.Parallel()
	alice, bob, carol, dave, x, y := newActor(t, true), newActor(t, true), newActor(t, false), newActor(t, false), newActor(t, false), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p, carol.p)
	carolX, carolY := carol.p, carol.p
	carolX.Recipient, carolY.Recipient = x.p.Recipient, y.p.Recipient
	daveX, daveY := dave.p, dave.p
	daveX.Recipient, daveY.Recipient = x.p.Recipient, y.p.Recipient
	a := d.child(base, alice, alice.p, bob.p, carolX, daveX)
	b := d.child(base, bob, alice.p, bob.p, carolY, daveY)
	got, err := d.merge(a, b)
	requireMerge(t, got, err, alice.p, bob.p)
}

// A device added as an admin on one branch and as a member on another joins
// as an admin: a role one branch gave counts, as any addition does.
func TestMergeKeepsARoleOneBranchGave(t *testing.T) {
	t.Parallel()
	alice, bob, carol := newActor(t, true), newActor(t, true), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	a := d.child(base, alice, alice.p, bob.p, admin(carol.p))
	b := d.child(base, bob, alice.p, bob.p, carol.p)
	got, err := d.merge(a, b)
	requireMerge(t, got, err, alice.p, bob.p, admin(carol.p))
}

// An admin removed on one branch still signs children of the Controls that
// listed it. Its branch counts for nothing: it cannot add anyone, even through
// a member it promoted.
func TestMergeDiscardsTheBranchOfARemovedAdmin(t *testing.T) {
	t.Parallel()
	alice, bob, carol, mallory := newActor(t, true), newActor(t, true), newActor(t, false), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	removed := d.child(base, alice, alice.p, carol.p)
	later := d.child(removed, alice, alice.p, admin(carol.p))
	// bob forks from the older Control after its removal and adds mallory.
	forked := d.child(base, bob, alice.p, bob.p, admin(mallory.p))
	got, err := d.merge(later, forked)
	requireMerge(t, got, err, alice.p, admin(carol.p))
	// alice is an admin of both heads and publishes it.
	if _, err := d.resolve(alice, []*Verified{later, forked}, got...); err != nil {
		t.Fatalf("the merge does not verify: %v", err)
	}
	deeper := d.child(forked, mallory, alice.p, bob.p, admin(mallory.p), carol.p)
	got, err = d.merge(later, deeper)
	requireMerge(t, got, err, alice.p, admin(carol.p))
}

// If the removed admin also removes the admin who removed it, the branches
// discard each other and the merge keeps what both heads keep. Here that is
// nobody, so the fork cannot be joined, as before; it does not bring the
// removed admin back.
func TestMergeOfARemovedAdminRemovingItsRemover(t *testing.T) {
	t.Parallel()
	alice, bob, carol, mallory := newActor(t, true), newActor(t, true), newActor(t, false), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	later := d.child(base, alice, alice.p, admin(carol.p))
	forked := d.child(base, bob, bob.p, admin(mallory.p))
	if _, err := d.merge(later, forked); !errors.Is(err, ErrInvalid) {
		t.Fatalf("the merge of a removed admin's counter-removal: %v", err)
	}
}

// Two admins removing each other discard both branches; the merge keeps what
// every head keeps, and an admin of both joins them.
func TestMergeOfMutualRemovalKeepsTheIntersection(t *testing.T) {
	t.Parallel()
	alice, bob, carol, dave := newActor(t, true), newActor(t, true), newActor(t, true), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p, carol.p)
	a := d.child(base, alice, alice.p, carol.p, dave.p)
	b := d.child(base, bob, bob.p, carol.p)
	got, err := d.merge(a, b)
	requireMerge(t, got, err, carol.p)
	if _, err := d.resolve(carol, []*Verified{a, b}, got...); err != nil {
		t.Fatalf("the merge does not verify: %v", err)
	}
}

// A change by an admin that its own branch later removed still counts.
func TestMergeKeepsChangesOfAnAdminRemovedOnItsOwnBranch(t *testing.T) {
	t.Parallel()
	alice, bob, carol, dave, erin := newActor(t, true), newActor(t, true), newActor(t, false), newActor(t, false), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	added := d.child(base, bob, alice.p, bob.p, carol.p)
	a := d.child(added, alice, alice.p, carol.p)
	b := d.child(base, alice, alice.p, bob.p, dave.p, erin.p)
	got, err := d.merge(a, b)
	requireMerge(t, got, err, alice.p, carol.p, dave.p, erin.p)
}

func TestMergeFailsWithoutAnAdmin(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, true)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	// Each admin demotes itself on its own branch; both branches stand.
	a := d.child(base, alice, member(alice.p), bob.p)
	b := d.child(base, bob, alice.p, member(bob.p))
	if _, err := d.merge(a, b); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a merge without an admin: %v", err)
	}
}

// compacted signs and verifies a successor of parent listing principals and
// records for resource "env".
func (d *testDAG) compacted(parent *Verified, by actor, records []digest.Digest, people ...person) *Verified {
	d.t.Helper()
	c := withEnvs(withPeople(Control{Workspace: testWorkspace, Parents: []digest.Digest{parent.Digest}, Height: parent.Height + 1, Author: by.p.ID, Envs: parent.Envs, Compactions: parent.Compactions, Policy: parent.Policy}, people...), "env")
	c.SetCompactionRecords("env", records)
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

func (d *testDAG) mergeCompactions(heads ...*Verified) []digest.Digest {
	d.t.Helper()
	heads = append([]*Verified(nil), heads...)
	sortVerified(heads)
	merged, err := Merge(heads, d.get)
	if err != nil {
		d.t.Fatal(err)
	}
	return merged.CompactionRecords("env")
}

// resolveCompactions signs a resolution of heads listing principals and
// records, and verifies it.
func (d *testDAG) resolveCompactions(by actor, heads []*Verified, records []digest.Digest, people ...person) error {
	d.t.Helper()
	ds := make([]digest.Digest, len(heads))
	var h uint64
	for i, p := range heads {
		ds[i] = p.Digest
		h = max(h, p.Height)
	}
	sortDigests(ds)
	c := withPeople(Control{Workspace: testWorkspace, Parents: ds, Height: h + 1, Author: by.p.ID, Envs: []Env{{Resource: "env"}}}, people...)
	c.SetCompactionRecords("env", records)
	blob, err := SignControl(&sortedHeads(heads)[0].Control, c, by.signer)
	if err != nil {
		return err
	}
	_, err = VerifyChild(heads, blob, d.get)
	return err
}

func sortedDigests(ds ...digest.Digest) []digest.Digest {
	ds = append([]digest.Digest(nil), ds...)
	sortDigests(ds)
	return ds
}

// A compaction replaces the records it covers and another adds its own; the
// merge keeps the new records of both and none that a branch replaced.
func TestMergeCompactionsKeepsAdditionsAndReplacements(t *testing.T) {
	t.Parallel()
	alice, bob, carol := newActor(t, true), newActor(t, true), newActor(t, false)
	r1, r2, r3 := digest.FromString("r1"), digest.FromString("r2"), digest.FromString("r3")
	d, genesis := newDAG(t, alice)
	base := d.compacted(genesis, alice, []digest.Digest{r1}, alice.p, bob.p)
	a := d.compacted(base, alice, []digest.Digest{r2}, alice.p, bob.p)
	b := d.compacted(base, bob, []digest.Digest{r1, r3}, alice.p, bob.p, carol.p)
	want := sortedDigests(r2, r3)
	if got := d.mergeCompactions(a, b); !slices.Equal(got, want) {
		t.Fatalf("merged records %v, want %v", got, want)
	}
	principals, err := d.merge(a, b)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.resolveCompactions(alice, []*Verified{a, b}, want, principals...); err != nil {
		t.Fatalf("the merge does not verify: %v", err)
	}
	if err := d.resolveCompactions(alice, []*Verified{a, b}, []digest.Digest{r1, r2, r3}, principals...); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a resolution keeping a replaced record verified: %v", err)
	}
	if err := d.resolveCompactions(alice, []*Verified{a, b}, nil, principals...); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a resolution dropping the records verified: %v", err)
	}
}

// An admin removed on one branch cannot put a record in force, or drop one,
// through a branch it forked from an older Control: that is the attack of a
// revoked admin deleting newer revisions under a record it signs afterwards.
func TestMergeCompactionsDiscardsTheBranchOfARemovedAdmin(t *testing.T) {
	t.Parallel()
	alice, bob, carol := newActor(t, true), newActor(t, true), newActor(t, false)
	r1, forged := digest.FromString("r1"), digest.FromString("forged")
	d, genesis := newDAG(t, alice)
	base := d.compacted(genesis, alice, []digest.Digest{r1}, alice.p, bob.p)
	removed := d.compacted(base, alice, []digest.Digest{r1}, alice.p, carol.p)
	forked := d.compacted(base, bob, []digest.Digest{forged}, alice.p, bob.p)
	if got := d.mergeCompactions(removed, forked); !slices.Equal(got, []digest.Digest{r1}) {
		t.Fatalf("merged records %v, want only %v", got, r1)
	}
	principals, err := d.merge(removed, forked)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.resolveCompactions(alice, []*Verified{removed, forked}, sortedDigests(r1, forged), principals...); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a resolution keeping the removed admin's record verified: %v", err)
	}
}

// When every branch is discarded only the records every head lists stay.
func TestMergeCompactionsOfMutualRemovalKeepsTheIntersection(t *testing.T) {
	t.Parallel()
	alice, bob, carol := newActor(t, true), newActor(t, true), newActor(t, true)
	r1, r2, r3 := digest.FromString("r1"), digest.FromString("r2"), digest.FromString("r3")
	d, genesis := newDAG(t, alice)
	base := d.compacted(genesis, alice, []digest.Digest{r1}, alice.p, bob.p, carol.p)
	a := d.compacted(base, alice, []digest.Digest{r1, r2}, alice.p, carol.p)
	b := d.compacted(base, bob, []digest.Digest{r1, r3}, bob.p, carol.p)
	if got := d.mergeCompactions(a, b); !slices.Equal(got, []digest.Digest{r1}) {
		t.Fatalf("merged records %v, want %v", got, r1)
	}
}

func named(p person, name string) person {
	p.Name = name
	return p
}

// A merge keeps the name each admin approved a device under, and a resolution
// may not rename anyone: names are part of what every verifier recomputes.
func TestMergeKeepsNamesAndRefusesARenamingResolution(t *testing.T) {
	t.Parallel()
	alice, bob, carol, dave := newActor(t, true), newActor(t, true), newActor(t, false), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, named(bob.p, "bob"))
	a := d.child(base, alice, alice.p, named(bob.p, "bob"), named(carol.p, "carol"))
	b := d.child(base, bob, alice.p, named(bob.p, "bob"), named(dave.p, "dave"))
	got, err := d.merge(a, b)
	requireMerge(t, got, err, alice.p, named(bob.p, "bob"), named(carol.p, "carol"), named(dave.p, "dave"))
	renamed := slices.Clone(got)
	for i := range renamed {
		if renamed[i].ID == carol.p.ID {
			renamed[i].Name = "admin"
		}
	}
	if _, err := d.resolve(bob, []*Verified{a, b}, renamed...); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a renaming resolution verified: %v", err)
	}
	if _, err := d.resolve(bob, []*Verified{a, b}, got...); err != nil {
		t.Fatalf("the merge does not verify: %v", err)
	}
}

func TestControlRefusesAnUnsafeName(t *testing.T) {
	t.Parallel()
	alice := newActor(t, true)
	if _, err := SignControl(nil, withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, named(alice.p, "a\nb")), alice.signer); !errors.Is(err, ErrInvalid) {
		t.Fatalf("control with an unsafe name signed: %v", err)
	}
}
