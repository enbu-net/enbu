package nexttrust_test

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func normalGrant(t *testing.T, r *nexttrust.RootProof, prev *nexttrust.GrantProof, term uint64, authority testDevice, base *nexttrust.AnchorProof, signers ...testDevice) *nexttrust.GrantProof {
	t.Helper()
	prevRef, baseRef := prev.Ref(), base.Ref()
	g := &nextwire.Grant{Workspace: r.Workspace(), Scope: nextwire.ScopeID{1}, Root: r.Ref(), Previous: &prevRef,
		Term: term, Authority: authority.id, Base: &baseRef}
	body, _, err := nextwire.EncodeGrantBody(g, limit)
	if err != nil {
		t.Fatal(err)
	}
	wire, ref := signed(t, nextwire.GrantStatement, body, signers...)
	proof, err := nexttrust.CheckGrant(r, prev, ref, wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	return proof
}

func normalFirst(t *testing.T, r *nexttrust.RootProof, g *nexttrust.GrantProof, authority testDevice, prev *nexttrust.AnchorProof) *nexttrust.AnchorProof {
	t.Helper()
	ref := prev.Ref()
	return anchor(t, g, anchorBody(t, r, g, 0, &ref, []nextwire.RecordRef{}), authority)
}

func expectHandover(t *testing.T, pin, first *nexttrust.AnchorProof, base, prev []*nexttrust.AnchorProof, want nexttrust.HandoverRelation) {
	t.Helper()
	got, err := nexttrust.CheckNormalHandover(pin, first, base, prev)
	if err != nil || got != want {
		t.Fatalf("got %v %v, want %v", got, err, want)
	}
}

func TestNormalHandoverExactPath(t *testing.T) {
	t.Parallel()
	d := devices(t, 3)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, r, nil, 1, d[1], d[0])
	chain, _ := anchorChain(t, r, g, d[1], 9)
	for base := 2; base <= 5; base++ {
		g1 := normalGrant(t, r, g, 4, d[2], chain[base], d[0])
		for newest := base; newest <= 8; newest++ {
			first := normalFirst(t, r, g1, d[2], chain[newest])
			expectHandover(t, chain[2], first, greedyPath(chain, 2, base), greedyPath(chain, base, newest), nexttrust.NormalHandoverLink)
		}
	}
	g1 := normalGrant(t, r, g, 4, d[2], chain[1], d[0])
	first := normalFirst(t, r, g1, d[2], chain[8])
	expectHandover(t, chain[2], first, []*nexttrust.AnchorProof{chain[1]}, greedyPath(chain, 1, 8), nexttrust.HandoverReviewRequired)
	if relation, err := nexttrust.CheckNormalHandover(chain[2], first, []*nexttrust.AnchorProof{chain[2]}, greedyPath(chain, 1, 8)); !errors.Is(err, nexttrust.ErrReference) || relation != nexttrust.HandoverUnknown {
		t.Fatal(relation, err)
	}
	if relation, err := nexttrust.CheckNormalHandover(chain[2], first, []*nexttrust.AnchorProof{chain[1]}, greedyPath(chain, 1, 7)); !errors.Is(err, nexttrust.ErrReference) || relation != nexttrust.HandoverUnknown {
		t.Fatal(relation, err)
	}
}

func TestNormalHandoverRecoveryAndFork(t *testing.T) {
	t.Parallel()
	d := devices(t, 4)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[3], true)}, d[0])
	g := grant(t, r, nil, 1, d[1], d[0])
	chain, bodies := anchorChain(t, r, g, d[1], 4)
	// The skipped intermediate Grant issued no Anchor but still needs review.
	recovery := normalGrant(t, r, g, 2, d[2], chain[1], d[3])
	later := normalGrant(t, r, recovery, 5, d[2], chain[1], d[0])
	first := normalFirst(t, r, later, d[2], chain[3])
	expectHandover(t, chain[1], first, greedyPath(chain, 1, 1), greedyPath(chain, 1, 3), nexttrust.HandoverReviewRequired)
	a, _, err := nextwire.DecodeAnchorBody(bodies[1], limit)
	if err != nil {
		t.Fatal(err)
	}
	a.Snapshot[0] ^= 1
	body, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	fork := anchor(t, g, body, d[1])
	gFork := normalGrant(t, r, g, 3, d[2], fork, d[0])
	fFork := normalFirst(t, r, gFork, d[2], fork)
	expectHandover(t, chain[1], fFork, []*nexttrust.AnchorProof{fork}, []*nexttrust.AnchorProof{fork}, nexttrust.HandoverForkAtPin)
	gEmergency := grant(t, r, g, 4, d[2], d[0])
	fEmergency := anchor(t, gEmergency, anchorBody(t, r, gEmergency, 0, nil, []nextwire.RecordRef{}), d[2])
	if _, err := nexttrust.CheckNormalHandover(chain[1], fEmergency, nil, nil); !errors.Is(err, nexttrust.ErrHandoverUnsupported) {
		t.Fatal(err)
	}
}
