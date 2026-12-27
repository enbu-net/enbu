package nexttrust_test

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func carryRoot(t *testing.T, prev *nexttrust.RootProof, d testDevice, refs ...nextwire.RecordRef) *nexttrust.RootProof {
	t.Helper()
	workspace, previous := prev.Workspace(), prev.Ref()
	r := &nextwire.Root{Number: prev.Number() + 1, Workspace: &workspace, Previous: &previous,
		Threshold: 1, Signers: []nextwire.RootSigner{rootSigner(d, false)}, Directory: nextwire.ScopeID{1},
		Grants: append([]nextwire.RecordRef{}, refs...)}
	body, _, err := nextwire.EncodeRootBody(r, limit)
	if err != nil {
		t.Fatal(err)
	}
	wire, ref := signed(t, nextwire.RootStatement, body, d)
	out, err := nexttrust.CheckRootUpdate(prev, ref, wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func carryProof(t *testing.T, prior *nexttrust.CarryProof, root *nexttrust.RootProof, gs ...*nexttrust.GrantProof) *nexttrust.CarryProof {
	t.Helper()
	c, err := nexttrust.CheckCarry(prior, root, gs)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func expectState(t *testing.T, c *nexttrust.CarryProof, g *nexttrust.GrantProof, want nexttrust.ActivationState, observed ...*nexttrust.GrantProof) {
	t.Helper()
	p, err := nexttrust.CheckActivation(c, g, observed)
	if err != nil || p.State() != want {
		t.Fatalf("got %v, %v; want %v", p.State(), err, want)
	}
}

func TestCarryContinuity(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	r0 := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g0 := grant(t, r0, nil, 1, d[1], d[0])
	c0 := carryProof(t, nil, r0)
	expectState(t, c0, g0, nexttrust.EligibleGrant)
	r1 := carryRoot(t, r0, d[0], g0.Ref())
	if _, err := nexttrust.CheckCarry(c0, r1, nil); !errors.Is(err, nexttrust.ErrCarry) {
		t.Fatal(err)
	}
	c1 := carryProof(t, c0, r1, g0)
	expectState(t, c1, g0, nexttrust.EligibleGrant)
	r2 := carryRoot(t, r1, d[0], g0.Ref())
	c2 := carryProof(t, c1, r2, g0)
	expectState(t, c2, g0, nexttrust.EligibleGrant)
	r3 := carryRoot(t, r2, d[0])
	c3 := carryProof(t, c2, r3)
	expectState(t, c3, g0, nexttrust.HistoricalGrant)
	r4 := carryRoot(t, r3, d[0], g0.Ref())
	if _, err := nexttrust.CheckCarry(c3, r4, []*nexttrust.GrantProof{g0}); !errors.Is(err, nexttrust.ErrCarry) {
		t.Fatal(err)
	}
	g3 := grant(t, r3, g0, 4, d[1], d[0])
	r4 = carryRoot(t, r3, d[0], g3.Ref())
	c4 := carryProof(t, c3, r4, g3)
	expectState(t, c4, g3, nexttrust.EligibleGrant)
	expectState(t, c4, g0, nexttrust.HistoricalGrant)
}

// Two signature sets over one body are one statement (record-ref in
// protocol.cddl), so a later Root may name the other record of a Grant.
func TestCarryAcceptsAnotherSignatureSetOfTheSameGrant(t *testing.T) {
	t.Parallel()
	d := devices(t, 3)
	r0 := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[2], false)}, d[0])
	a := grant(t, r0, nil, 1, d[1], d[0])
	b := grant(t, r0, nil, 1, d[1], d[0], d[2])
	if a.Ref().Statement != b.Ref().Statement || a.Ref().Object == b.Ref().Object {
		t.Fatal("not two records of one statement")
	}
	c0 := carryProof(t, nil, r0)
	r1 := carryRoot(t, r0, d[0], a.Ref())
	c1 := carryProof(t, c0, r1, a)
	r2 := carryRoot(t, r1, d[0], b.Ref())
	c2 := carryProof(t, c1, r2, b)
	expectState(t, c2, b, nexttrust.EligibleGrant)
	expectState(t, c2, a, nexttrust.EligibleGrant)
	// The Root names one exact record, which the caller must supply.
	if _, err := nexttrust.CheckCarry(c1, r2, []*nexttrust.GrantProof{a}); !errors.Is(err, nexttrust.ErrCarry) {
		t.Fatal(err)
	}
}

func TestCarryObservedTermsAndDuplicateScope(t *testing.T) {
	t.Parallel()
	d := devices(t, 3)
	r0 := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g0 := grant(t, r0, nil, 1, d[1], d[0])
	c0 := carryProof(t, nil, r0)
	r1 := carryRoot(t, r0, d[0], g0.Ref())
	c1 := carryProof(t, c0, r1, g0)
	g1 := grant(t, r1, g0, 2, d[1], d[0])
	fork := grant(t, r1, g0, 2, d[2], d[0])
	expectState(t, c1, g0, nexttrust.HistoricalGrant, g1)
	expectState(t, c1, g1, nexttrust.EligibleGrant, g0)
	expectState(t, c1, g1, nexttrust.GrantForkObserved, fork)
	later := grant(t, r1, g1, 3, d[1], d[0])
	expectState(t, c1, g1, nexttrust.HistoricalGrant, fork, later)
	expectState(t, c1, g1, nexttrust.HistoricalGrant, later, fork)
	r2 := carryRoot(t, r1, d[0], g1.Ref())
	c2 := carryProof(t, c1, r2, g1)
	expectState(t, c2, g1, nexttrust.EligibleGrant)
	r2 = carryRoot(t, r1, d[0], g0.Ref(), g1.Ref())
	if _, err := nexttrust.CheckCarry(c1, r2, []*nexttrust.GrantProof{g0, g1}); !errors.Is(err, nexttrust.ErrCarry) {
		t.Fatal(err)
	}
	r2 = carryRoot(t, r1, d[0], g1.Ref(), g1.Ref())
	if _, err := nexttrust.CheckCarry(c1, r2, []*nexttrust.GrantProof{g1, g1}); !errors.Is(err, nexttrust.ErrCarry) {
		t.Fatal(err)
	}
	r2 = carryRoot(t, r1, d[0], g1.Ref())
	if _, err := nexttrust.CheckCarry(c1, r2, []*nexttrust.GrantProof{fork}); !errors.Is(err, nexttrust.ErrCarry) {
		t.Fatal(err)
	}
}

func TestActivationRecoveryAndOtherRoot(t *testing.T) {
	t.Parallel()
	d := devices(t, 3)
	r0 := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[2], true)}, d[0])
	c0 := carryProof(t, nil, r0)
	g0 := grant(t, r0, nil, 1, d[1], d[0])
	rec := grant(t, r0, g0, 2, d[1], d[2])
	later := grant(t, r0, rec, 3, d[1], d[0])
	expectState(t, c0, rec, nexttrust.GrantReviewRequired)
	expectState(t, c0, later, nexttrust.GrantReviewRequired)
	left := update(t, r0, 1, []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[2], true)}, d[0])
	right := carryRoot(t, r0, d[0])
	cRight := carryProof(t, c0, right)
	gLeft := grant(t, left, g0, 4, d[1], d[0])
	expectState(t, cRight, gLeft, nexttrust.InactiveGrant)
	// Even a current-Root signature cannot establish a succession
	// whose supplied prior Grant was signed under a different Root fork.
	gRight := grant(t, right, gLeft, 5, d[1], d[0])
	expectState(t, cRight, gRight, nexttrust.InactiveGrant)
}
