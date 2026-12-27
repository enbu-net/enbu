package nexttrust_test

import (
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestRootReplacementRequiresOldAndNewThresholds(t *testing.T) {
	t.Parallel()
	d := devices(t, 3)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	body := rootBody(t, r, 1, rootSigner(d[1], false))
	for _, only := range []testDevice{d[0], d[1]} {
		wire, ref := signed(t, nextwire.RootStatement, body, only)
		if _, err := nexttrust.CheckRootUpdate(r, ref, wire, limit); !errors.Is(err, nexttrust.ErrThreshold) {
			t.Fatal("one threshold missing", err)
		}
	}
	wire, ref := signed(t, nextwire.RootStatement, body, d[0], d[1])
	got, err := nexttrust.CheckRootUpdate(r, ref, wire, limit)
	if err != nil || got.Number() != 1 || got.Workspace() != r.Workspace() || got.RecoveryOnly() || got.ReviewRequiredOnPath() {
		t.Fatal(got, err)
	}
	extra, extraRef := signed(t, nextwire.RootStatement, body, d[0], d[1], d[2])
	if _, err := nexttrust.CheckRootUpdate(r, extraRef, extra, limit); !errors.Is(err, nexttrust.ErrSignatureList) {
		t.Fatal("unknown signature extra accepted", err)
	}
	sigs := signatures(t, nextwire.RootStatement, body, d[0], d[1])
	sigs[1].Value[0] ^= 1
	bad, badRef, err := nextwire.EncodeTrustEnvelope(nextwire.RootStatement, body, sigs, limit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nexttrust.CheckRootUpdate(r, badRef, bad, limit); err == nil {
		t.Fatal("invalid included signature accepted")
	}
}

func TestRootOverlappingExactCardsCountInEachSet(t *testing.T) {
	t.Parallel()
	d := devices(t, 4)
	old := genesis(t, 2, []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[1], false), rootSigner(d[2], false)}, d[0], d[1])
	next := []nextwire.RootSigner{rootSigner(d[1], false), rootSigner(d[2], false), rootSigner(d[3], false)}
	n := update(t, old, 2, next, d[1], d[2])
	if n.Number() != 1 || n.ReviewRequiredOnPath() {
		t.Fatal("shared signatures did not meet both thresholds")
	}
	// A union count of two does not imply either individual threshold.
	body := rootBody(t, old, 2, next...)
	wire, ref := signed(t, nextwire.RootStatement, body, d[0], d[3])
	if _, err := nexttrust.CheckRootUpdate(old, ref, wire, limit); !errors.Is(err, nexttrust.ErrThreshold) {
		t.Fatal("counted a union as two thresholds", err)
	}
}

func TestRootRecoveryOnlyClassificationIsSticky(t *testing.T) {
	t.Parallel()
	d := devices(t, 3)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[2], true)}, d[0])
	next := []nextwire.RootSigner{rootSigner(d[1], false), rootSigner(d[2], true)}
	recovery := update(t, r, 1, next, d[2])
	if !recovery.RecoveryOnly() || !recovery.ReviewRequiredOnPath() {
		t.Fatal("recovery-only Root update lost its review status")
	}
	later := update(t, recovery, 1, next, d[1])
	if later.RecoveryOnly() || !later.ReviewRequiredOnPath() {
		t.Fatal("later device signature erased prior unresolved review")
	}
}

func TestEquivalentRootEnvelopesAndExactLinks(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	signers := []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[1], false)}
	body := rootBody(t, nil, 1, signers...)
	wire1, ref1 := signed(t, nextwire.RootStatement, body, d[0])
	wire2, ref2 := signed(t, nextwire.RootStatement, body, d[1])
	if ref1.Statement != ref2.Statement || ref1.Object == ref2.Object {
		t.Fatal("expected distinct envelopes")
	}
	r1, err := nexttrust.CheckGenesis(ref1, wire1, limit)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := nexttrust.CheckGenesis(ref2, wire2, limit)
	if err != nil {
		t.Fatal(err)
	}
	if r1.Workspace() != r2.Workspace() {
		t.Fatal("genesis workspace followed object rather than statement")
	}
	if _, err := nexttrust.CheckGenesis(ref2, wire1, limit); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal("ignored exact genesis object reference", err)
	}
	child := rootBody(t, r2, 1, signers...)
	childWire, childRef := signed(t, nextwire.RootStatement, child, d[0])
	if _, err := nexttrust.CheckRootUpdate(r1, childRef, childWire, limit); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal("accepted unsupplied linked representation", err)
	}
	c1, err := nexttrust.CheckRootUpdate(r2, childRef, childWire, limit)
	if err != nil {
		t.Fatal(err)
	}
	alt, altRef := signed(t, nextwire.RootStatement, child, d[1])
	c2, err := nexttrust.CheckRootUpdate(r2, altRef, alt, limit)
	if err != nil || nexttrust.RootSiblingFork(c1, c2) {
		t.Fatal("equivalent child envelopes reported fork", err)
	}
	forkBody := rootBody(t, r2, 1, rootSigner(d[0], false))
	forkWire, forkRef := signed(t, nextwire.RootStatement, forkBody, d[0])
	fork, err := nexttrust.CheckRootUpdate(r2, forkRef, forkWire, limit)
	if err != nil || !nexttrust.RootSiblingFork(c1, fork) {
		t.Fatal("distinct sibling statements were not classified as fork", err)
	}
}

func TestRootIdentityTransitionsUnsupported(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	base := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[1], true)}, d[0])
	changed := makeCard(t, d[0].signer, "p256")
	if changed.id == d[0].id {
		t.Fatal("fixture card did not change")
	}
	body := rootBody(t, base, 1, rootSigner(changed, false))
	wire, ref := signed(t, nextwire.RootStatement, body, d[0])
	if _, err := nexttrust.CheckRootUpdate(base, ref, wire, limit); !errors.Is(err, nexttrust.ErrIdentityTransition) {
		t.Fatal("same-key card rotation silently accepted", err)
	}
	roleBody := rootBody(t, base, 1, rootSigner(d[0], false), rootSigner(d[1], false))
	roleWire, roleRef := signed(t, nextwire.RootStatement, roleBody, d[0])
	if _, err := nexttrust.CheckRootUpdate(base, roleRef, roleWire, limit); !errors.Is(err, nexttrust.ErrIdentityTransition) {
		t.Fatal("same-key recovery role transition silently accepted", err)
	}
}

func TestRootRejectsInvalidPriorProofAndDuplicateSignatureList(t *testing.T) {
	t.Parallel()
	d := devices(t, 1)
	body := rootBody(t, nil, 1, rootSigner(d[0], false))
	wire, ref := signed(t, nextwire.RootStatement, body, d[0])
	if _, err := nexttrust.CheckRootUpdate(&nexttrust.RootProof{}, ref, wire, limit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal("zero RootProof accepted", err)
	}
	sig := signatures(t, nextwire.RootStatement, body, d[0])[0]
	type rawSigned struct {
		_          struct{} `cbor:",toarray"`
		Body       []byte
		Signatures []nextwire.Signature
	}
	dup, err := artifact.EncodeBounded(&rawSigned{Body: body, Signatures: []nextwire.Signature{sig, sig}}, limit)
	if err != nil {
		t.Fatal(err)
	}
	dupRef := nextwire.RecordRef{Statement: ref.Statement, Object: nextwire.ObjectID(sha256.Sum256(dup))}
	if _, err := nexttrust.CheckGenesis(dupRef, dup, limit); err == nil {
		t.Fatal("duplicate signature list accepted")
	}
}

// Enumerate every nonempty subset of the union. This independently computes
// old and new counts rather than deriving the expected answer from the
// implementation. Shared cards count in both sets but not twice in either.
func TestRootThresholdTruthTable(t *testing.T) {
	t.Parallel()
	d := devices(t, 4)
	old := genesis(t, 2, []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[1], false), rootSigner(d[2], true)}, d[0], d[1])
	body := rootBody(t, old, 2, rootSigner(d[1], false), rootSigner(d[2], true), rootSigner(d[3], false))
	for mask := 1; mask < 1<<len(d); mask++ {
		var selected []testDevice
		oldCount, newCount := 0, 0
		for i, s := range d {
			if mask&(1<<i) == 0 {
				continue
			}
			selected = append(selected, s)
			if i < 3 {
				oldCount++
			}
			if i > 0 {
				newCount++
			}
		}
		wire, ref := signed(t, nextwire.RootStatement, body, selected...)
		_, err := nexttrust.CheckRootUpdate(old, ref, wire, limit)
		if oldCount >= 2 && newCount >= 2 {
			if err != nil {
				t.Fatalf("mask=%04b: valid dual threshold rejected: %v", mask, err)
			}
		} else if !errors.Is(err, nexttrust.ErrThreshold) {
			t.Fatalf("mask=%04b: expected independent threshold rejection, got %v", mask, err)
		}
	}
}

func TestRootIdentityTransitionsAcrossGap(t *testing.T) {
	t.Parallel()
	d := devices(t, 3)
	initial := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[2], true)}, d[0])
	gap := update(t, initial, 1, []nextwire.RootSigner{rootSigner(d[1], false)}, d[0], d[1])
	again := update(t, gap, 1, []nextwire.RootSigner{rootSigner(d[1], false), rootSigner(d[0], false)}, d[1])
	if again.Number() != 2 {
		t.Fatal("re-add identical ordinary card failed")
	}
	changed := makeCard(t, d[0].signer, "p256")
	for _, candidate := range []nextwire.RootSigner{rootSigner(changed, false), rootSigner(d[2], false)} {
		body := rootBody(t, gap, 1, rootSigner(d[1], false), candidate)
		wire, ref := signed(t, nextwire.RootStatement, body, d[1])
		if _, err := nexttrust.CheckRootUpdate(gap, ref, wire, limit); !errors.Is(err, nexttrust.ErrIdentityTransition) {
			t.Fatal("changed known identity across gap silently accepted", err)
		}
	}
}
