package nexttrust_test

import (
	"errors"
	"math/bits"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func anchorChain(t *testing.T, root *nexttrust.RootProof, g *nexttrust.GrantProof, authority testDevice, count int) ([]*nexttrust.AnchorProof, [][]byte) {
	t.Helper()
	chain := make([]*nexttrust.AnchorProof, 0, count)
	bodies := make([][]byte, 0, count)
	for seq := range count {
		skips := make([]nextwire.RecordRef, 0, bits.Len(uint(seq)))
		var previous *nextwire.RecordRef
		if seq > 0 {
			ref := chain[seq-1].Ref()
			previous = &ref
			for power := 1; power <= seq; power *= 2 {
				skips = append(skips, chain[seq-power].Ref())
			}
		}
		body := anchorBody(t, root, g, uint64(seq), previous, skips)
		chain = append(chain, anchor(t, g, body, authority))
		bodies = append(bodies, body)
	}
	return chain, bodies
}

func greedyPath(chain []*nexttrust.AnchorProof, pinSeq, newestSeq int) []*nexttrust.AnchorProof {
	path := []*nexttrust.AnchorProof{chain[newestSeq]}
	for newestSeq > pinSeq {
		newestSeq -= 1 << (bits.Len(uint(newestSeq-pinSeq)) - 1)
		path = append(path, chain[newestSeq])
	}
	return path
}

func TestAnchorAuthorityAndFirstEmergencyShape(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	root := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, root, nil, 1, d[1], d[0])
	body := anchorBody(t, root, g, 0, nil, []nextwire.RecordRef{})
	wire, ref := signed(t, nextwire.AnchorStatement, body, d[1])
	if _, err := nexttrust.CheckAnchor(g, ref, wire, d[1].wire, limit); err != nil {
		t.Fatal(err)
	}
	if _, err := nexttrust.CheckAnchor(g, ref, wire, d[0].wire, limit); !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal("unappointed authority card accepted", err)
	}
	wrong, wrongRef := signed(t, nextwire.AnchorStatement, body, d[0])
	if _, err := nexttrust.CheckAnchor(g, wrongRef, wrong, d[1].wire, limit); !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal("unappointed key signature accepted", err)
	}
	previous := nextwire.RecordRef{}
	wrongBody := anchorBody(t, root, g, 0, &previous, []nextwire.RecordRef{})
	wrong, wrongRef = signed(t, nextwire.AnchorStatement, wrongBody, d[1])
	if _, err := nexttrust.CheckAnchor(g, wrongRef, wrong, d[1].wire, limit); !errors.Is(err, nexttrust.ErrLink) {
		t.Fatal("emergency first Anchor had previous link", err)
	}
}

func TestDeterministicBoundedSameTermPinPaths(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	root := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, root, nil, 1, d[1], d[0])
	chain, _ := anchorChain(t, root, g, d[1], 33)
	// Exhaust every earlier pin/current sequence pair in this independently
	// constructed signed chain. No path depends on a storage listing order.
	for current := range chain {
		for pin := 0; pin <= current; pin++ {
			path := greedyPath(chain, pin, current)
			if len(path) > bits.Len(uint(current-pin))+1 {
				t.Fatal("test path exceeded bound")
			}
			got, err := nexttrust.CheckSameTermPath(chain[pin], path)
			want := nexttrust.DescendsFromPin
			if pin == current {
				want = nexttrust.SameStatement
			}
			if err != nil || got != want {
				t.Fatalf("pin=%d current=%d relation=%v err=%v", pin, current, got, err)
			}
		}
	}
	if got, err := nexttrust.CheckSameTermPath(chain[1], []*nexttrust.AnchorProof{chain[8], chain[7], chain[1]}); err == nil || got != nexttrust.Unknown {
		t.Fatal("non-greedy path accepted", got, err)
	}
}

func TestEquivalentAnchorObjectsAndForkAtPin(t *testing.T) {
	t.Parallel()
	d := devices(t, 1)
	authority := p256Device(t)
	root := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, root, nil, 1, authority, d[0])
	chain, bodies := anchorChain(t, root, g, authority, 9)
	pin := chain[1]
	// The current P-256 signer can emit a distinct valid envelope for the
	// same statement. Object addresses differ, statement identity does not.
	alt := anchor(t, g, bodies[1], authority)
	if alt.Ref().Statement != pin.Ref().Statement || alt.Ref().Object == pin.Ref().Object {
		t.Fatal("fixture did not produce equivalent representations")
	}
	if nexttrust.AnchorSiblingFork(pin, alt) {
		t.Fatal("equivalent signed representations are not a fork")
	}
	path := greedyPath(chain, 1, 8)
	if got, err := nexttrust.CheckSameTermPath(alt, path); err != nil || got != nexttrust.DescendsFromPin {
		t.Fatal("statement-equivalent pin rejected", got, err)
	}
	bad := append([]*nexttrust.AnchorProof(nil), path...)
	bad[len(bad)-1] = alt
	if got, err := nexttrust.CheckSameTermPath(pin, bad); !errors.Is(err, nexttrust.ErrReference) || got != nexttrust.Unknown {
		t.Fatal("linked object ID ignored or malformed link called fork", got, err)
	}
	a, _, err := nextwire.DecodeAnchorBody(bodies[1], limit)
	if err != nil {
		t.Fatal(err)
	}
	a.Snapshot = nextwire.ObjectID{9}
	forkBody, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	fork := anchor(t, g, forkBody, authority)
	if !nexttrust.AnchorSiblingFork(pin, fork) {
		t.Fatal("different valid statement at same position did not fork")
	}
	if got, err := nexttrust.CheckSameTermPath(fork, path); err != nil || got != nexttrust.ForkAtPin {
		t.Fatal("exact position statement fork not classified", got, err)
	}
}

func TestAnchorRejectsZeroProof(t *testing.T) {
	t.Parallel()
	if _, err := nexttrust.CheckAnchor(&nexttrust.GrantProof{}, nextwire.RecordRef{}, nil, nil, limit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal("zero GrantProof accepted", err)
	}
	if got, err := nexttrust.CheckSameTermPath(&nexttrust.AnchorProof{}, []*nexttrust.AnchorProof{{}}); err == nil || got != nexttrust.Unknown {
		t.Fatal("zero AnchorProof accepted", got, err)
	}
}
