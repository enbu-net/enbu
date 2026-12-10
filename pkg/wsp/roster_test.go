package wsp

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

const prod = "secrets/prod"

// change signs and verifies the successor of parent that mutate makes.
func (d *testDAG) change(parent *Verified, by actor, mutate func(*Control)) (*Verified, error) {
	d.t.Helper()
	c := parent.Control
	c.Principals = slices.Clone(parent.Principals)
	c.Bindings = slices.Clone(parent.Bindings)
	c.Envs = cloneEnvs(parent.Envs)
	c.Compactions = cloneCompactions(parent.Compactions)
	c.Parents, c.Height, c.Author = []digest.Digest{parent.Digest}, parent.Height+1, by.p.ID
	mutate(&c)
	blob, err := SignControl(&parent.Control, c, by.signer)
	if err != nil {
		return nil, err
	}
	v, err := VerifyChild([]*Verified{parent}, blob, d.get)
	if err != nil {
		return nil, err
	}
	d.m[v.Digest], d.blobs[v.Digest] = v, blob
	return v, nil
}

func (d *testDAG) mustChange(parent *Verified, by actor, mutate func(*Control)) *Verified {
	d.t.Helper()
	v, err := d.change(parent, by, mutate)
	if err != nil {
		d.t.Fatal(err)
	}
	return v
}

// restrictedProd lists prod, readable only by alice, whose editor role she
// gives herself in the change that creates it.
func restrictedProd(alice actor) func(*Control) {
	return func(c *Control) {
		c.Envs = append(c.Envs, Env{Resource: prod, Labels: []string{"restricted"}})
		c.SetBinding(Binding{Device: alice.p.ID, Role: "editor", Env: prod}, true)
	}
}

func reads(t *testing.T, c Control, who actor, env string) bool {
	t.Helper()
	ok, err := c.Allows(who.p.ID, policy.EnvRead, policy.Target{Env: env})
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestRequiredActions(t *testing.T) {
	t.Parallel()
	alice, bob, carol := newActor(t, true), newActor(t, false), newActor(t, false)
	base := withPeople(Control{Envs: []Env{{Resource: prod}}}, alice.p, bob.p)
	base.SetCompactionRecords(prod, []digest.Digest{digest.SHA384.FromString("r")})
	for name, tc := range map[string]struct {
		mutate func(*Control)
		want   []policy.Request
	}{
		"nothing": {func(*Control) {}, nil},
		"approve": {func(c *Control) { admit(c, carol.p) }, []policy.Request{
			{Action: policy.MemberApprove}, {Action: policy.RoleAssign, Target: policy.Target{Role: "member"}}}},
		"remove": {func(c *Control) { c.RemovePrincipal(bob.p.ID) }, []policy.Request{
			{Action: policy.MemberRemove, Target: policy.Target{Device: string(bob.p.ID)}}}},
		"rename": {func(c *Control) {
			c.Principals[slices.IndexFunc(c.Principals, func(p Principal) bool { return p.ID == bob.p.ID })].Name = "bob"
		}, []policy.Request{
			{Action: policy.MemberRename, Target: policy.Target{Device: string(bob.p.ID)}}}},
		"promote": {func(c *Control) { c.SetBinding(Binding{Device: bob.p.ID, Role: "admin"}, true) }, []policy.Request{
			{Action: policy.RoleAssign, Target: policy.Target{Role: "admin"}}}},
		"demote": {func(c *Control) { c.SetBinding(Binding{Device: alice.p.ID, Role: "admin"}, false) }, []policy.Request{
			{Action: policy.RoleUnassign, Target: policy.Target{Role: "admin"}}}},
		"give a role on an environment": {func(c *Control) { c.SetBinding(Binding{Device: bob.p.ID, Role: "viewer", Env: prod}, true) }, []policy.Request{
			{Action: policy.RoleAssign, Target: policy.Target{Role: "viewer", Env: prod}}}},
		"create": {func(c *Control) { *c = c.WithEnv("secrets/dev") }, []policy.Request{{Action: policy.EnvCreate}}},
		"create labeled": {func(c *Control) {
			c.Envs = append(c.Envs, Env{Resource: "secrets/dev", Labels: []string{"restricted"}})
		}, []policy.Request{
			{Action: policy.EnvCreate}, {Action: policy.EnvConfigure, Target: policy.Target{Env: "secrets/dev"}}}},
		"label": {func(c *Control) { c.Envs[0].Labels = []string{"restricted"} }, []policy.Request{
			{Action: policy.EnvConfigure, Target: policy.Target{Env: prod}}}},
		"purge": {func(c *Control) { c.Envs, c.Compactions = nil, nil }, []policy.Request{
			{Action: policy.EnvPurge, Target: policy.Target{Env: prod}}}},
		"compact": {func(c *Control) { c.SetCompactionRecords(prod, []digest.Digest{digest.SHA384.FromString("s")}) }, []policy.Request{
			{Action: policy.HistoryCompact, Target: policy.Target{Env: prod}},
			{Action: policy.EnvWrite, Target: policy.Target{Env: prod}}}},
		"policy":  {func(c *Control) { c.Policy = []byte("package enbu\n") }, []policy.Request{{Action: policy.PolicyChange}}},
		"storage": {func(c *Control) { c.Storage = "s3://bucket/next" }, []policy.Request{{Action: policy.StorageMigrate}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			next := base
			next.Principals = slices.Clone(base.Principals)
			next.Bindings = slices.Clone(base.Bindings)
			next.Envs = cloneEnvs(base.Envs)
			next.Compactions = cloneCompactions(base.Compactions)
			tc.mutate(&next)
			got := requiredActions(&base, new(next.canonical()))
			if !slices.Equal(got, tc.want) {
				t.Fatalf("required %v, want %v", got, tc.want)
			}
		})
	}
}

func TestACompactorMustAlsoBeAWriter(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, true)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	withProd := d.mustChange(base, alice, restrictedProd(alice))
	compactorPolicy := append(bytes.Clone(withProd.Policy), []byte(`
grants contains {"device": d, "action": "history.compact", "target": {"env": e.id}} if {
	some d in devices
	has(d, "admin")
	some e in input.roster.envs
}
`)...)
	compactor := d.mustChange(withProd, alice, func(c *Control) { c.Policy = compactorPolicy })
	if ok, err := compactor.Allows(bob.p.ID, policy.HistoryCompact, policy.Target{Env: prod}); err != nil || !ok {
		t.Fatalf("compaction grant = %v, %v", ok, err)
	}
	if ok, err := compactor.Allows(bob.p.ID, policy.EnvWrite, policy.Target{Env: prod}); err != nil || ok {
		t.Fatalf("write grant = %v, %v", ok, err)
	}
	if _, err := d.change(compactor, bob, func(c *Control) {
		c.SetCompactionRecords(prod, []digest.Digest{digest.SHA384.FromString("record")})
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a non-writer listed a compaction record: %v", err)
	}
}

func TestAChildMustChangeSomething(t *testing.T) {
	t.Parallel()
	alice := newActor(t, true)
	d, genesis := newDAG(t, alice)
	if _, err := d.change(genesis, alice, func(*Control) {}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an empty change: %v", err)
	}
}

func TestAMemberCreatesEnvironmentsButGivesNoRoles(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	if _, err := d.change(base, bob, func(c *Control) { *c = c.WithEnv("secrets/dev") }); err != nil {
		t.Fatalf("a member creating an environment: %v", err)
	}
	for name, mutate := range map[string]func(*Control){
		"promote itself":    func(c *Control) { c.SetBinding(Binding{Device: bob.p.ID, Role: "admin"}, true) },
		"remove an admin":   func(c *Control) { c.RemovePrincipal(alice.p.ID) },
		"change the policy": func(c *Control) { c.Policy = append(slices.Clone(c.Policy), '\n') },
		"move the storage":  func(c *Control) { c.Storage = "s3://attacker/bucket" },
		"compact": func(c *Control) {
			*c = c.WithEnv("secrets/dev")
			c.SetCompactionRecords("secrets/dev", []digest.Digest{digest.SHA384.FromString("r")})
		},
	} {
		if _, err := d.change(base, bob, mutate); !errors.Is(err, ErrInvalid) {
			t.Errorf("a member may %s: %v", name, err)
		}
	}
}

func TestAnAdminGivesOnlyRolesOnEnvironmentsItReads(t *testing.T) {
	t.Parallel()
	alice, bob, carol := newActor(t, true), newActor(t, true), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p, carol.p)
	withProd := d.mustChange(base, alice, restrictedProd(alice))
	if !reads(t, withProd.Control, alice, prod) || reads(t, withProd.Control, bob, prod) || reads(t, withProd.Control, carol, prod) {
		t.Fatal("prod is not restricted to alice")
	}
	for name, mutate := range map[string]func(*Control){
		"give itself a role": func(c *Control) { c.SetBinding(Binding{Device: bob.p.ID, Role: "viewer", Env: prod}, true) },
		"give carol a role":  func(c *Control) { c.SetBinding(Binding{Device: carol.p.ID, Role: "editor", Env: prod}, true) },
		"lift the restriction": func(c *Control) {
			c.Envs[slices.IndexFunc(c.Envs, func(e Env) bool { return e.Resource == prod })].Labels = nil
		},
		"take alice's role":     func(c *Control) { c.SetBinding(Binding{Device: alice.p.ID, Role: "editor", Env: prod}, false) },
		"compact what it reads": func(c *Control) { c.SetCompactionRecords(prod, []digest.Digest{digest.SHA384.FromString("r")}) },
	} {
		if _, err := d.change(withProd, bob, mutate); !errors.Is(err, ErrInvalid) {
			t.Errorf("an admin who cannot read prod may %s: %v", name, err)
		}
	}
	shared := d.mustChange(withProd, alice, func(c *Control) { c.SetBinding(Binding{Device: carol.p.ID, Role: "viewer", Env: prod}, true) })
	if !reads(t, shared.Control, carol, prod) {
		t.Fatal("alice could not share prod with carol")
	}
	// Removing a device takes its roles with it, whoever removes it.
	removed := d.mustChange(shared, bob, func(c *Control) { c.RemovePrincipal(carol.p.ID) })
	if slices.ContainsFunc(removed.Bindings, func(b Binding) bool { return b.Device == carol.p.ID }) {
		t.Fatal("a removed device kept its roles")
	}
}

// generous lets every admin give any role, so only CheckWidening stops an
// admin who cannot read an environment from giving itself access to it.
func generous(t *testing.T) []byte {
	t.Helper()
	src := bytes.Replace(policy.DefaultSource(), []byte("# An environment's roles are handed out only by an admin who can read it,"), []byte(`grants contains {"device": d, "action": a, "target": {"role": r, "env": e.id}} if {
	some d in devices
	has(d, "admin")
	some e in input.roster.envs
	some r, role in roles
	role.scope == "env"
	some a in {"role.assign", "role.unassign"}
}

# An environment's roles are handed out only by an admin who can read it,`), 1)
	if bytes.Equal(src, policy.DefaultSource()) {
		t.Fatal("the default policy changed; update generous")
	}
	return src
}

func TestNoPolicyLetsANonReaderGrantReading(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, true)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	withProd := d.mustChange(base, alice, restrictedProd(alice))
	lenient := d.mustChange(withProd, alice, func(c *Control) { c.Policy = generous(t) })
	if _, err := d.change(lenient, bob, func(c *Control) { c.SetBinding(Binding{Device: bob.p.ID, Role: "viewer", Env: prod}, true) }); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a non-reader gave itself prod: %v", err)
	}
	// Taking a role away widens nothing, so the policy alone decides.
	if _, err := d.change(lenient, bob, func(c *Control) { c.SetBinding(Binding{Device: alice.p.ID, Role: "editor", Env: prod}, false) }); err != nil {
		t.Fatalf("an admin the policy lets take a role away: %v", err)
	}
	if _, err := d.change(lenient, alice, func(c *Control) { c.SetBinding(Binding{Device: bob.p.ID, Role: "viewer", Env: prod}, true) }); err != nil {
		t.Fatalf("a reader sharing prod: %v", err)
	}
}

// Most environments are ones the Control does not list. An admin without the
// member role reads none of them, and must not be able to change that alone:
// not by taking the role, nor by listing an environment storage already
// holds with a role for itself, nor by approving a device of its own.
func TestANonReaderCannotOpenUnlistedEnvironments(t *testing.T) {
	t.Parallel()
	const existing = "secrets/default"
	alice, bob, mallory := newActor(t, true), newActor(t, true), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	adminOnly := d.mustChange(base, alice, func(c *Control) { c.SetBinding(Binding{Device: bob.p.ID, Role: "member"}, false) })
	if reads(t, adminOnly.Control, bob, existing) {
		t.Fatal("an admin without the member role reads an unlisted environment")
	}
	for name, mutate := range map[string]func(*Control){
		"taking the member role": func(c *Control) { c.SetBinding(Binding{Device: bob.p.ID, Role: "member"}, true) },
		"listing the environment with a role for itself": func(c *Control) {
			c.Envs = append(c.Envs, Env{Resource: existing, Labels: []string{"restricted"}})
			c.SetBinding(Binding{Device: bob.p.ID, Role: "editor", Env: existing}, true)
			c.SetBinding(Binding{Device: alice.p.ID, Role: "editor", Env: existing}, true)
		},
		"approving a device of its own": func(c *Control) { admit(c, mallory.p) },
	} {
		if _, err := d.change(adminOnly, bob, mutate); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := d.change(adminOnly, alice, mutate); err != nil {
			t.Errorf("%s, by an admin who reads: %v", name, err)
		}
	}
}

func TestThePolicyDecidesWhoChangesIt(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, true)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	locked := bytes.Replace(policy.DefaultSource(), []byte(`workspace_actions_of_admin := {"member.approve", "policy.change", "storage.migrate"}`), []byte(`workspace_actions_of_admin := {"member.approve", "storage.migrate"}`), 1)
	if _, err := d.change(base, alice, func(c *Control) { c.Policy = locked }); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a policy nobody may change: %v", err)
	}
	if _, err := d.change(base, alice, func(c *Control) { c.Policy = []byte("package enbu\n\nimport rego.v1\n\nroles := {\n") }); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a policy that does not compile: %v", err)
	}
	// A policy may ask for more than one signature; a Control has one, so
	// nothing can change the policy alone any more.
	quorum := bytes.Replace(policy.DefaultSource(), []byte(`allow_change if {`), []byte(`allow_change if {
	count(input.change.signers) >= 2`), 1)
	if bytes.Equal(quorum, policy.DefaultSource()) {
		t.Fatal("the default policy changed; update quorum")
	}
	strict := d.mustChange(base, alice, func(c *Control) { c.Policy = quorum })
	if _, err := d.change(strict, alice, func(c *Control) { c.Policy = policy.DefaultSource() }); !errors.Is(err, ErrInvalid) {
		t.Fatalf("one signer changed a quorum policy: %v", err)
	}
}

func TestGenesisUsesTheDefaultPolicy(t *testing.T) {
	t.Parallel()
	alice := newActor(t, true)
	blob, d, err := NewGenesis(testWorkspace, alice.p.Principal, alice.signer)
	if err != nil {
		t.Fatal(err)
	}
	v, err := VerifyGenesis(testWorkspace, blob, d)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(v.Policy, policy.DefaultSource()) || !v.HasRole(alice.p.ID, "admin") || !v.HasRole(alice.p.ID, "member") {
		t.Fatalf("genesis = %+v", v.Control)
	}
}

func TestUpdateControlRefusesWhatThePolicyForbids(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := storagetest.NewMemory()
	alice, bob := newActor(t, true), newActor(t, false)
	g, err := CreateControl(ctx, store, testWorkspace, alice.p.Principal, alice.signer)
	if err != nil {
		t.Fatal(err)
	}
	addMember(t, store, g.Digest, alice, bob)
	_, err = UpdateControl(ctx, store, load(t, store, g.Digest), bob.signer, func(c *Control) error {
		c.SetBinding(Binding{Device: bob.p.ID, Role: "admin"}, true)
		return nil
	})
	if !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("a member promoting itself: %v", err)
	}
	if revs, _ := store.Discover(ctx, "control", ""); len(revs) != 2 {
		t.Fatalf("a refused change was published: %d controls", len(revs))
	}
}

func TestMergeTakesThePolicyOneBranchChanged(t *testing.T) {
	t.Parallel()
	alice, bob, carol := newActor(t, true), newActor(t, true), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	a := d.mustChange(base, alice, func(c *Control) { c.Policy = generous(t) })
	b := d.child(base, bob, alice.p, bob.p, carol.p)
	merged, err := Merge(sortedHeads([]*Verified{a, b}), d.get)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(merged.Policy, generous(t)) || len(merged.Principals) != 3 {
		t.Fatalf("merged %d principals under %q", len(merged.Principals), merged.Policy)
	}
	c := d.mustChange(base, bob, func(c *Control) { c.Policy = append(slices.Clone(c.Policy), '\n') })
	merged, err = Merge(sortedHeads([]*Verified{a, c}), d.get)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(merged.Policy, base.Policy) {
		t.Fatal("two different policies did not fall back to the base's")
	}
}

// Each branch was allowed, but together they would let carol read prod,
// which neither allows: the join keeps only what both heads keep.
func TestMergeLetsNobodyReadWhatNoHeadAllows(t *testing.T) {
	t.Parallel()
	alice, bob, carol := newActor(t, true), newActor(t, true), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.mustChange(d.child(genesis, alice, alice.p, bob.p), alice, restrictedProd(alice))
	open := d.mustChange(base, alice, func(c *Control) {
		c.Envs[slices.IndexFunc(c.Envs, func(e Env) bool { return e.Resource == prod })].Labels = nil
	})
	joined := d.mustChange(base, bob, func(c *Control) { admit(c, carol.p) })
	if reads(t, open.Control, carol, prod) || reads(t, joined.Control, carol, prod) {
		t.Fatal("a head lets carol read prod")
	}
	heads := sortedHeads([]*Verified{open, joined})
	merged, err := Merge(heads, d.get)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := merged.Principal(carol.p.ID); ok && reads(t, merged, carol, prod) {
		t.Fatal("the join lets carol read prod")
	}
	if _, err := d.resolveMerged(alice, heads); err != nil {
		t.Fatalf("the join does not verify: %v", err)
	}
}

// resolveMerged signs and verifies the Merge of heads.
func (d *testDAG) resolveMerged(by actor, heads []*Verified) (*Verified, error) {
	d.t.Helper()
	merged, err := Merge(heads, d.get)
	if err != nil {
		return nil, err
	}
	merged.Workspace, merged.Author = testWorkspace, by.p.ID
	for _, h := range heads {
		merged.Parents = append(merged.Parents, h.Digest)
		merged.Height = max(merged.Height, h.Height+1)
	}
	sortDigests(merged.Parents)
	blob, err := SignControl(&sortedHeads(heads)[0].Control, merged, by.signer)
	if err != nil {
		return nil, err
	}
	return VerifyChild(heads, blob, d.get)
}

// A member that lost its role on one branch cannot keep changing the
// Control through another.
func TestMergeDiscardsTheBranchOfADemotedMember(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	created := d.mustChange(base, bob, func(c *Control) { *c = c.WithEnv("secrets/dev") })
	demoted := d.mustChange(base, alice, func(c *Control) { c.SetBinding(Binding{Device: bob.p.ID, Role: "member"}, false) })
	merged, err := Merge(sortedHeads([]*Verified{created, demoted}), d.get)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := merged.Env("secrets/dev"); ok {
		t.Fatal("the branch of a demoted member counted")
	}
}

func TestResolutionNeedsTheRightToChangeThePolicy(t *testing.T) {
	t.Parallel()
	alice, bob, carol := newActor(t, true), newActor(t, false), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	a := d.mustChange(base, alice, func(c *Control) { admit(c, carol.p) })
	b := d.mustChange(base, bob, func(c *Control) { *c = c.WithEnv("secrets/dev") })
	heads := sortedHeads([]*Verified{a, b})
	merged, err := Merge(heads, d.get)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.resolve(bob, heads, peopleOf(merged)...); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a member joined a fork: %v", err)
	}
	if _, err := d.resolve(alice, heads, peopleOf(merged)...); err != nil {
		t.Fatalf("an admin joining the fork: %v", err)
	}
}

func TestValidateRoster(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	base := withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID, Envs: []Env{{Resource: prod}}}, alice.p)
	for name, mutate := range map[string]func(*Control){
		"no policy":         func(c *Control) { c.Policy = nil },
		"a stranger's role": func(c *Control) { c.Bindings = append(c.Bindings, Binding{Device: bob.p.ID, Role: "member"}) },
		"an invalid role":   func(c *Control) { c.Bindings = append(c.Bindings, Binding{Device: alice.p.ID, Role: "Admin"}) },
		"a role on an unknown env": func(c *Control) {
			c.Bindings = append(c.Bindings, Binding{Device: alice.p.ID, Role: "viewer", Env: "secrets/dev"})
		},
		"an invalid label":       func(c *Control) { c.Envs[0].Labels = []string{"no spaces"} },
		"an unnamed environment": func(c *Control) { c.Envs = append(c.Envs, Env{}) },
		"compactions of an unknown": func(c *Control) {
			c.SetCompactionRecords("secrets/dev", []digest.Digest{digest.SHA384.FromString("r")})
		},
	} {
		c := base
		c.Bindings = slices.Clone(base.Bindings)
		c.Envs = cloneEnvs(base.Envs)
		mutate(&c)
		if err := new(c.canonical()).Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := new(base.canonical()).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestAnAdminMovesTheStorage(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	d, genesis := newDAG(t, alice)
	base := d.child(genesis, alice, alice.p, bob.p)
	if _, err := d.change(base, alice, func(c *Control) { c.Storage = "s3://bucket/next" }); err != nil {
		t.Fatalf("an admin moving the storage: %v", err)
	}
}
