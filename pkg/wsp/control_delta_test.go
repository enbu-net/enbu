package wsp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

// A Control stores only what it changes, so its size does not grow with the
// team: approving the twentieth member costs what approving the second did.
func TestControlSizeDoesNotGrowWithMembers(t *testing.T) {
	t.Parallel()
	store, alice, genesis := workspace(t)
	var first, last int
	for i := range 20 {
		v := addMember(t, store, genesis, alice, newActor(t, false))
		blob, err := store.FetchHead(context.Background(), "control", "", v.Digest)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = len(blob)
		}
		last = len(blob)
	}
	if last > first+first/4 {
		t.Fatalf("approving the 20th member stores %d bytes, the 1st %d", last, first)
	}
	head := load(t, store, genesis).Heads[0]
	if len(head.Principals) != 21 {
		t.Fatalf("head lists %d principals, want 21", len(head.Principals))
	}
}

// Applying the change of a Control to its parent gives back the Control.
func TestControlChangeRoundTrips(t *testing.T) {
	t.Parallel()
	alice, bob, carol := newActor(t, true), newActor(t, false), newActor(t, false)
	base := withEnvs(withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p, bob.p), "secrets/a", "secrets/b")
	base.SetCompactionRecords("secrets/a", []digest.Digest{digest.SHA384.FromString("r1")})
	base = base.canonical()
	next := withPeople(Control{Workspace: testWorkspace, Parents: []digest.Digest{digest.SHA384.FromString("p")}, Height: 1, Author: alice.p.ID,
		Envs: base.Envs, Compactions: base.Compactions, Policy: []byte("package enbu\n")}, alice.p, named(carol.p, "carol"))
	next.Envs = []Env{{Resource: "secrets/a", Labels: []string{"restricted"}}}
	next.SetCompactionRecords("secrets/a", []digest.Digest{digest.SHA384.FromString("r2")})
	next.SetBinding(Binding{Device: carol.p.ID, Role: "editor", Env: "secrets/a"}, true)
	next = next.canonical()
	got, err := applyDiff(&base, &next)
	if err != nil {
		t.Fatal(err)
	}
	if !sameContent(&got, &next) || got.Author != next.Author || got.Height != next.Height {
		t.Fatalf("round trip lost the change:\n got %+v\nwant %+v", got, next)
	}
	// Every kind of change appears in the body.
	b := diffControl(&base, &next)
	if len(b.Put) != 1 || len(b.Drop) != 1 || len(b.Bind) == 0 || len(b.Unbind) == 0 || len(b.PutEnvs) != 1 || len(b.DropEnvs) != 1 || len(b.PutCompactions) != 1 || b.Policy == nil {
		t.Fatalf("body = %+v", b)
	}
}

// A change has one encoding: naming what does not change, or what is not
// there, is refused.
func TestControlChangeMustBeMinimal(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	base := canonicalOf(withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p))
	parent := []digest.Digest{digest.SHA384.FromString("p")}
	for name, b := range map[string]controlBody{
		"unchanged principal": {Put: []Principal{alice.p.Principal}},
		"drop a stranger":     {Drop: []signing.DeviceID{bob.p.ID}},
		"bind what is bound":  {Bind: []Binding{{Device: alice.p.ID, Role: "member"}}},
		"unbind what is not":  {Unbind: []Binding{{Device: alice.p.ID, Role: "viewer", Env: "secrets/x"}}},
		"unchanged policy":    {Policy: base.Policy},
		"drop unknown env":    {DropEnvs: []string{"secrets/x"}},
		"unsorted":            {Put: []Principal{bob.p.Principal, alice.p.Principal}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			b.Workspace, b.Parents, b.Height, b.Author = testWorkspace, parent, 1, alice.p.ID
			if _, err := applyControl(&base, &b); !errors.Is(err, ErrInvalid) {
				t.Fatalf("accepted: %v", err)
			}
		})
	}
	// A principal added through a change is checked like one in a genesis.
	bad := bob.p.Principal
	bad.Recipient = "age1notarecipient"
	b := controlBody{Workspace: testWorkspace, Parents: parent, Height: 1, Author: alice.p.ID, Put: []Principal{bad}}
	if _, err := applyControl(&base, &b); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a bad recipient was accepted: %v", err)
	}
}

// Dropping a principal without unbinding its roles leaves a binding to
// nobody, which does not validate.
func TestControlDropNeedsItsBindingsDropped(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	base := canonicalOf(withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p, bob.p))
	b := controlBody{Workspace: testWorkspace, Parents: []digest.Digest{digest.SHA384.FromString("p")}, Height: 1, Author: alice.p.ID, Drop: []signing.DeviceID{bob.p.ID}}
	if _, err := materialize(&b, &base); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a dangling binding was accepted: %v", err)
	}
}

// A device that accepted a head loads the same view without verifying its
// ancestors again, in a process that remembers nothing.
func TestLoadTrustsAcceptedAncestors(t *testing.T) {
	t.Parallel()
	store, alice, genesis := workspace(t)
	for range 3 {
		addMember(t, store, genesis, alice, newActor(t, false))
	}
	head := load(t, store, genesis).Heads[0]
	ClearCaches()
	view, err := LoadControl(context.Background(), store, testWorkspace, genesis, []digest.Digest{head.Digest})
	if err != nil {
		t.Fatal(err)
	}
	got, err := view.Head()
	if err != nil || got.Digest != head.Digest || !sameContent(&got.Control, &head.Control) || len(view.Digests()) != 4 {
		t.Fatalf("view from the checkpoint differs (%d controls): %v", len(view.Digests()), err)
	}
}

// Takeovers belong to the Control that lists them: they survive the round
// trip, a child does not inherit them, and they must be well formed.
func TestTakeoversAreAControlsOwn(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	base := canonicalOf(withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p, bob.p))
	heads := []digest.Digest{digest.SHA384.FromString("h1"), digest.SHA384.FromString("h2")}
	slices.Sort(heads)
	next := base
	next.Parents, next.Height = []digest.Digest{digest.SHA384.FromString("p")}, 1
	next.Takeovers = []TakeoverSet{{Resource: "secrets/a", Heads: heads}}
	got, err := applyDiff(&base, &next)
	if err != nil {
		t.Fatal(err)
	}
	if h := got.TakeoverHeads("secrets/a"); !slices.Equal(h, heads) {
		t.Fatalf("takeovers after the round trip = %v", h)
	}
	child := got
	child.Parents, child.Height = []digest.Digest{digest.SHA384.FromString("c")}, 2
	child.Takeovers = nil
	inherited, err := applyDiff(&got, &child)
	if err != nil {
		t.Fatal(err)
	}
	if len(inherited.Takeovers) != 0 {
		t.Fatalf("a child inherited takeovers %v", inherited.Takeovers)
	}
	for name, sets := range map[string][]TakeoverSet{
		"no resource":     {{Heads: heads}},
		"no heads":        {{Resource: "secrets/a"}},
		"unsorted heads":  {{Resource: "secrets/a", Heads: []digest.Digest{heads[1], heads[0]}}},
		"unsorted sets":   {{Resource: "secrets/b", Heads: heads}, {Resource: "secrets/a", Heads: heads}},
		"duplicate heads": {{Resource: "secrets/a", Heads: []digest.Digest{heads[0], heads[0]}}},
	} {
		c := next
		c.Takeovers = sets
		if err := c.validateStructure(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A Control's storage is inherited, round-trips through the delta only when
// it changes, moves in a merge wherever a branch moved it (the smallest URL
// when they disagree), and is bounded.
func TestStorageIsInheritedAndMerged(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	base := canonicalOf(withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p, bob.p))
	next := base
	next.Parents, next.Height = []digest.Digest{digest.SHA384.FromString("p")}, 1
	next.Storage = "s3://bucket/next"
	moved, err := applyDiff(&base, &next)
	if err != nil {
		t.Fatal(err)
	}
	if moved.Storage != next.Storage {
		t.Fatalf("storage after the round trip = %q", moved.Storage)
	}
	child := moved
	child.Parents, child.Height = []digest.Digest{digest.SHA384.FromString("c")}, 2
	child.Bindings = append(slices.Clone(child.Bindings), Binding{Device: bob.p.ID, Role: "admin"})
	body := diffControl(&moved, &child)
	if body.Storage != "" {
		t.Fatalf("an unchanged storage is stored again: %q", body.Storage)
	}
	inherited, err := applyControl(&moved, &body)
	if err != nil {
		t.Fatal(err)
	}
	if inherited.Storage != next.Storage {
		t.Fatalf("a child lost the storage: %q", inherited.Storage)
	}
	body.Storage = moved.Storage
	if _, err := applyControl(&moved, &body); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a child naming its unchanged storage: %v", err)
	}

	other := base
	other.Storage = "s3://bucket/other"
	for name, tc := range map[string]struct {
		heads []Control
		want  string
	}{
		"one branch moves":     {[]Control{next, base}, next.Storage},
		"both move alike":      {[]Control{next, next}, next.Storage},
		"branches disagree":    {[]Control{next, other}, next.Storage}, // the smaller URL
		"neither branch moves": {[]Control{base, base}, ""},
	} {
		if got := union(&base, tc.heads, nil).Storage; got != tc.want {
			t.Errorf("%s: union storage %q, want %q", name, got, tc.want)
		}
	}
	if got := intersection(&base, []Control{next, other}).Storage; got != "" {
		t.Errorf("intersection of disagreeing branches moved to %q", got)
	}

	// That intersection is stored against a parent that moved: the delta
	// must say it moves back, or no verifier rebuilds the merge it lists.
	merged := intersection(&base, []Control{next, other})
	merged.Parents, merged.Height = []digest.Digest{digest.SHA384.FromString("m")}, 2
	body = diffControl(&moved, &merged)
	if !body.ClearStorage {
		t.Fatal("a return to the first storage is not stored")
	}
	back, err := applyControl(&moved, &body)
	if err != nil || back.Storage != "" {
		t.Fatalf("returning to the first storage = %q, %v", back.Storage, err)
	}
	unmoved := base
	unmoved.Parents, unmoved.Height = []digest.Digest{digest.SHA384.FromString("u")}, 1
	unmoved.Bindings = append(slices.Clone(unmoved.Bindings), Binding{Device: bob.p.ID, Role: "admin"})
	for name, bad := range map[string]struct {
		parent *Control
		body   controlBody
	}{
		"genesis":         {nil, controlBody{Workspace: testWorkspace, Author: alice.p.ID, Policy: []byte("p"), ClearStorage: true}},
		"never moved":     {&base, diffControl(&base, &unmoved)},
		"clear and named": {&moved, body},
	} {
		bad.body.ClearStorage = true
		if name == "clear and named" {
			bad.body.Storage = "s3://bucket/third"
		}
		if _, err := applyControl(bad.parent, &bad.body); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: clearing storage: %v", name, err)
		}
	}

	long := next
	long.Storage = "s3://" + strings.Repeat("b", maxStorageURL)
	if err := long.validateStructure(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an overlong storage URL: %v", err)
	}
}
