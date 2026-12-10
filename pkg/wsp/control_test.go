package wsp

import (
	"errors"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/opencontainers/go-digest"
)

// genesisOf signs a one-admin genesis Control and returns its stored bytes and digest.
func genesisOf(t *testing.T, founder actor) ([]byte, digest.Digest) {
	t.Helper()
	blob, err := SignControl(nil, withPeople(Control{Workspace: testWorkspace, Author: founder.p.ID}, founder.p), founder.signer)
	if err != nil {
		t.Fatal(err)
	}
	return blob, digest.SHA384.FromBytes(blob)
}

// nextOf signs the successor of prev with the given principals.
func nextOf(t *testing.T, prev *Verified, by actor, people ...person) []byte {
	t.Helper()
	c := withPeople(Control{Workspace: testWorkspace, Parents: []digest.Digest{prev.Digest}, Height: prev.Height + 1,
		Author: by.p.ID, Envs: prev.Envs, Compactions: prev.Compactions, Policy: prev.Policy}, people...)
	blob, err := SignControl(&prev.Control, c, by.signer)
	if err != nil {
		t.Fatal(err)
	}
	return blob
}

func TestControlGrowsOnlyThroughSignedSuccessors(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	blob, d := genesisOf(t, alice)
	genesis, err := VerifyGenesis(testWorkspace, blob, d)
	if err != nil {
		t.Fatal(err)
	}
	next, err := VerifyChild([]*Verified{genesis}, nextOf(t, genesis, alice, alice.p, bob.p), nil)
	if err != nil {
		t.Fatal(err)
	}
	if next.Height != 1 || len(next.Recipients()) != 2 {
		t.Fatalf("unexpected control: %+v", next.Control)
	}
	if _, ok := next.Principal(bob.p.ID); !ok {
		t.Fatal("bob is not a principal")
	}
}

func TestOutsiderCannotSignControl(t *testing.T) {
	t.Parallel()
	alice, mallory := newActor(t, true), newActor(t, true)
	blob, d := genesisOf(t, alice)
	genesis, _ := VerifyGenesis(testWorkspace, blob, d)
	forged := nextOf(t, genesis, mallory, alice.p, mallory.p)
	if _, err := VerifyChild([]*Verified{genesis}, forged, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("control signed by an outsider was accepted: %v", err)
	}
}

func TestMemberCannotSignControl(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	blob, d := genesisOf(t, alice)
	genesis, _ := VerifyGenesis(testWorkspace, blob, d)
	g1, err := VerifyChild([]*Verified{genesis}, nextOf(t, genesis, alice, alice.p, bob.p), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyChild([]*Verified{g1}, nextOf(t, g1, bob, alice.p, bob.p), nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("member-signed control accepted: %v", err)
	}
}

func TestControlTampering(t *testing.T) {
	t.Parallel()
	alice, bob, mallory := newActor(t, true), newActor(t, false), newActor(t, false)
	blob, d := genesisOf(t, alice)
	genesis, _ := VerifyGenesis(testWorkspace, blob, d)
	signed, err := DecodeSigned(nextOf(t, genesis, alice, alice.p, bob.p))
	if err != nil {
		t.Fatal(err)
	}
	// bobAt edits bob's entry wherever sorting placed it.
	bobAt := func(c *Control, f func(*Principal)) {
		for i := range c.Principals {
			if c.Principals[i].ID == bob.p.ID {
				f(&c.Principals[i])
			}
		}
	}
	for name, mutate := range map[string]func(*Control){
		"swap recipient":   func(c *Control) { bobAt(c, func(p *Principal) { p.Recipient = mallory.p.Recipient }) },
		"swap signing key": func(c *Control) { bobAt(c, func(p *Principal) { p.Signing = mallory.p.Signing }) },
		"add principal":    func(c *Control) { admit(c, mallory.p) },
		"promote":          func(c *Control) { c.Bindings = append(c.Bindings, Binding{Device: bob.p.ID, Role: "admin"}) },
		"replace policy":   func(c *Control) { c.Policy = []byte("package enbu\n") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			c, err := decodeControl(signed.Body, &genesis.Control)
			if err != nil {
				t.Fatal(err)
			}
			mutate(&c)
			body, _ := encMode.Marshal(diffControl(&genesis.Control, new(c.canonical())))
			if string(body) == string(signed.Body) {
				t.Fatal("mutation did not change the body")
			}
			tampered, _ := Signed{Body: body, Signature: signed.Signature}.Encode()
			if _, err := VerifyChild([]*Verified{genesis}, tampered, nil); !errors.Is(err, ErrInvalid) {
				t.Fatalf("tampered control accepted: %v", err)
			}
		})
	}
}

func TestWrongKeyRejected(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	bad := bob.p.Principal
	bad.ID = alice.p.ID // claims alice's device id with bob's key
	c := withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p, person{Principal: bad})
	if err := c.Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mismatched device id accepted: %v", err)
	}
	bad.ID = bob.p.ID
	bad.Signing = alice.p.Signing
	c = withPeople(c, alice.p, person{Principal: bad})
	if err := new(c.canonical()).Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mismatched signing key accepted: %v", err)
	}
}

func TestVerifyGenesisChecksTrustedDigest(t *testing.T) {
	t.Parallel()
	alice := newActor(t, true)
	blob, d := genesisOf(t, alice)
	if _, err := VerifyGenesis(testWorkspace, blob, digest.SHA384.FromString("other")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("untrusted genesis accepted: %v", err)
	}
	if _, err := VerifyGenesis("0192f3a0-7c1e-7a55-9d3c-000000000000", blob, d); !errors.Is(err, ErrInvalid) {
		t.Fatalf("control of another workspace accepted: %v", err)
	}
}

func TestSuccessorMustFollowItsPredecessor(t *testing.T) {
	t.Parallel()
	alice := newActor(t, true)
	blob, d := genesisOf(t, alice)
	genesis, _ := VerifyGenesis(testWorkspace, blob, d)
	wrong := *genesis
	wrong.Digest = digest.SHA384.FromString("not the genesis")
	if _, err := VerifyChild([]*Verified{&wrong}, nextOf(t, genesis, alice, alice.p), nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("successor of another predecessor accepted: %v", err)
	}
	skipped := *genesis
	skipped.Height = 5
	if _, err := VerifyChild([]*Verified{&skipped}, nextOf(t, genesis, alice, alice.p), nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("height gap accepted: %v", err)
	}
}

func TestGenesisAuthorMustBeAllowedToChangeThePolicy(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	blob, err := SignControl(nil, withPeople(Control{Workspace: testWorkspace, Author: bob.p.ID}, alice.p, bob.p), bob.signer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyGenesis(testWorkspace, blob, digest.SHA384.FromBytes(blob)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("genesis signed by a member: %v", err)
	}
	blob, err = SignControl(nil, withPeople(Control{Workspace: testWorkspace, Author: bob.p.ID}, bob.p), bob.signer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyGenesis(testWorkspace, blob, digest.SHA384.FromBytes(blob)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("genesis nobody may change: %v", err)
	}
	if _, err := SignControl(nil, withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p), bob.signer); !errors.Is(err, ErrInvalid) {
		t.Fatalf("signer other than author: %v", err)
	}
}

// looseSigned has the same fields as Signed but encodes them body-first, which
// is valid CBOR but not the canonical key order.
type looseSigned struct {
	Body      []byte `cbor:"body"`
	Signature []byte `cbor:"sig"`
}

func TestNonCanonicalEncodingRejected(t *testing.T) {
	t.Parallel()
	alice := newActor(t, true)
	blob, _ := genesisOf(t, alice)
	if _, err := DecodeSigned(blob); err != nil {
		t.Fatalf("canonical blob rejected: %v", err)
	}
	s, _ := DecodeSigned(blob)
	loose, err := cbor.Marshal(looseSigned(s))
	if err != nil {
		t.Fatal(err)
	}
	if string(loose) == string(blob) {
		t.Fatal("the loose encoding is the canonical one")
	}
	// Decoding alone succeeds; it is the canonical check that must reject it.
	var plain Signed
	if err := decMode.Unmarshal(loose, &plain); err != nil {
		t.Fatalf("test input is not valid CBOR: %v", err)
	}
	if _, err := DecodeSigned(loose); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "non-canonical") {
		t.Fatalf("non-canonical encoding accepted: %v", err)
	}
	if _, err := DecodeSigned(append(append([]byte{}, blob...), 0)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("trailing bytes accepted: %v", err)
	}
}

func TestOversizedObjectsAreRejectedBeforeParsing(t *testing.T) {
	t.Parallel()
	if _, err := DecodeSigned(make([]byte, MaxSignedBytes+1)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized object: %v", err)
	}
}

// forkedControls signs two competing children of a common Control: bob
// becomes an admin on one branch and carol joins on the other.
func forkedControls(t *testing.T, alice, bob, carol actor) (*testDAG, *Verified, *Verified) {
	t.Helper()
	d, genesis := newDAG(t, alice)
	withBob := d.child(genesis, alice, alice.p, bob.p)
	adminBob := bob.p
	adminBob.Admin = true
	a := d.child(withBob, alice, alice.p, adminBob)
	b := d.child(withBob, alice, alice.p, bob.p, carol.p)
	return d, a, b
}

func TestResolutionMustListExactlyTheMerge(t *testing.T) {
	t.Parallel()
	alice, bob, carol, mallory := newActor(t, true), newActor(t, false), newActor(t, false), newActor(t, false)
	d, a, b := forkedControls(t, alice, bob, carol)
	heads := []*Verified{a, b}

	adminBob := bob.p
	adminBob.Admin = true
	if _, err := d.resolve(alice, heads, alice.p, adminBob, carol.p); err != nil {
		t.Fatalf("the merge of both branches: %v", err)
	}
	adminCarol := carol.p
	adminCarol.Admin = true
	swapped := carol.p
	swapped.Recipient = mallory.p.Recipient
	for name, principals := range map[string][]person{
		"dropping a principal":       {alice.p, adminBob},
		"dropping a promotion":       {alice.p, bob.p, carol.p},
		"adding a principal":         {alice.p, adminBob, carol.p, mallory.p},
		"promoting someone":          {alice.p, adminBob, adminCarol},
		"changing a recipient":       {alice.p, adminBob, swapped},
		"the intersection of before": {alice.p, bob.p},
	} {
		if _, err := d.resolve(alice, heads, principals...); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestResolutionNeedsAnAdminOfEveryHead(t *testing.T) {
	t.Parallel()
	alice, bob, carol := newActor(t, true), newActor(t, false), newActor(t, false)
	d, a, b := forkedControls(t, alice, bob, carol)
	// bob is an admin on a but only a member on b.
	adminBob := bob.p
	adminBob.Admin = true
	if _, err := d.resolve(bob, []*Verified{a, b}, alice.p, adminBob, carol.p); !errors.Is(err, ErrInvalid) {
		t.Fatalf("resolution signed by an admin of only one head: %v", err)
	}
}

func TestResolutionMustNameAllItsParents(t *testing.T) {
	t.Parallel()
	alice, bob, carol := newActor(t, true), newActor(t, false), newActor(t, false)
	d, a, b := forkedControls(t, alice, bob, carol)
	adminBob := bob.p
	adminBob.Admin = true
	v, err := d.resolve(alice, []*Verified{a, b}, alice.p, adminBob, carol.p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyChild([]*Verified{a}, d.blobs[v.Digest], d.get); !errors.Is(err, ErrInvalid) {
		t.Fatalf("resolution checked against a subset of its parents: %v", err)
	}
	if _, err := VerifyChild([]*Verified{a, b}, d.blobs[v.Digest], nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("resolution checked without its ancestors: %v", err)
	}
}
