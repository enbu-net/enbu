package nexttrust_test

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestGrantHistoricalSignatureThresholdAndExactReferences(t *testing.T) {
	t.Parallel()
	d := devices(t, 4)
	root := genesis(t, 2, []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[1], false), rootSigner(d[2], true)}, d[0], d[1])
	gbody := grantBody(t, root, nil, nextwire.ScopeID{1}, 1, d[3])
	wire, ref := signed(t, nextwire.GrantStatement, gbody, d[0])
	if _, err := nexttrust.CheckGrant(root, nil, ref, wire, limit); !errors.Is(err, nexttrust.ErrThreshold) {
		t.Fatal("insufficient Grant signatures", err)
	}
	// Recovery signatures can contribute to the historical threshold;
	// they do not replace the required device-key capacity in the Root.
	wire, ref = signed(t, nextwire.GrantStatement, gbody, d[0], d[2])
	g, err := nexttrust.CheckGrant(root, nil, ref, wire, limit)
	if err != nil || g.RecoveryOnly() || !nexttrust.GrantRootOnChain(g, root) {
		t.Fatal(g, err)
	}
	extra, extraRef := signed(t, nextwire.GrantStatement, gbody, d[0], d[2], d[3])
	if _, err := nexttrust.CheckGrant(root, nil, extraRef, extra, limit); !errors.Is(err, nexttrust.ErrSignatureList) {
		t.Fatal("unknown Grant signature extra accepted", err)
	}
	decoded, _, err := nextwire.DecodeGrantBody(gbody, limit)
	if err != nil {
		t.Fatal(err)
	}
	decoded.Root.Object[0] ^= 1
	badBody, _, err := nextwire.EncodeGrantBody(decoded, limit)
	if err != nil {
		t.Fatal(err)
	}
	badWire, badRef := signed(t, nextwire.GrantStatement, badBody, d[0], d[2])
	if _, err := nexttrust.CheckGrant(root, nil, badRef, badWire, limit); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal("Grant ignored referenced Root object", err)
	}
	decoded.Root = root.Ref()
	decoded.Workspace[0] ^= 1
	wrong, _, err := nextwire.EncodeGrantBody(decoded, limit)
	if err != nil {
		t.Fatal(err)
	}
	wrongWire, wrongRef := signed(t, nextwire.GrantStatement, wrong, d[0], d[2])
	if _, err := nexttrust.CheckGrant(root, nil, wrongRef, wrongWire, limit); !errors.Is(err, nexttrust.ErrLink) {
		t.Fatal("Grant accepted wrong workspace", err)
	}
}

func TestGrantSuccessionRecoveryReviewAndFork(t *testing.T) {
	t.Parallel()
	d := devices(t, 3)
	root := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[2], true)}, d[0])
	g0 := grant(t, root, nil, 1, d[1], d[0])
	rec := grant(t, root, g0, 2, d[1], d[2])
	later := grant(t, root, rec, 4, d[1], d[0])
	if !rec.RecoveryOnly() || later.RecoveryOnly() {
		t.Fatal("recovery signature classification lost")
	}
	if review, err := nexttrust.GrantPathReviewRequired(g0, later); err != nil || !review {
		t.Fatal("intermediate recovery-only Grant not classified", review, err)
	}
	if review, err := nexttrust.GrantPathReviewRequired(rec, later); err != nil || review {
		t.Fatal("classified the already supplied starting Grant as a later Grant", review, err)
	}
	fork := grant(t, root, g0, 2, d[0], d[0])
	if !nexttrust.GrantSiblingFork(rec, fork) {
		t.Fatal("distinct Grants at same term did not report fork")
	}
	sameTerm := grantBody(t, root, later, nextwire.ScopeID{1}, later.Term(), d[1])
	wire, ref := signed(t, nextwire.GrantStatement, sameTerm, d[0])
	if _, err := nexttrust.CheckGrant(root, later, ref, wire, limit); !errors.Is(err, nexttrust.ErrLink) {
		t.Fatal("non-increasing term accepted", err)
	}
	wrongScope := grantBody(t, root, g0, nextwire.ScopeID{2}, 5, d[1])
	wire, ref = signed(t, nextwire.GrantStatement, wrongScope, d[0])
	if _, err := nexttrust.CheckGrant(root, g0, ref, wire, limit); !errors.Is(err, nexttrust.ErrLink) {
		t.Fatal("different scope succession accepted", err)
	}
}

func TestGrantRootOnChainDoesNotImplyActivation(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	genesisRoot := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	left := update(t, genesisRoot, 1, []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[1], false)}, d[0])
	right := update(t, genesisRoot, 1, []nextwire.RootSigner{rootSigner(d[1], false)}, d[0], d[1])
	g := grant(t, left, nil, 1, d[1], d[0])
	if nexttrust.GrantRootOnChain(g, right) {
		t.Fatal("sibling Root was considered on another chain")
	}
	later := update(t, left, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	if !nexttrust.GrantRootOnChain(g, later) {
		t.Fatal("historical Root membership lost")
	}
	// No function in this proof package claims the older Grant is active.
}

func TestZeroGrantRootProofRejected(t *testing.T) {
	t.Parallel()
	if _, err := nexttrust.CheckGrant(&nexttrust.RootProof{}, nil, nextwire.RecordRef{}, nil, limit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal("zero RootProof accepted in Grant check", err)
	}
	if nexttrust.GrantSiblingFork(&nexttrust.GrantProof{}, &nexttrust.GrantProof{}) {
		t.Fatal("zero Grant proofs classified as fork")
	}
}
