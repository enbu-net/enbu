package nexttrust_test

import (
	"errors"
	"math/bits"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func coverageChain(t *testing.T, r *nexttrust.RootProof, g *nexttrust.GrantProof, authority testDevice, count, horizonSeq int) ([]*nexttrust.AnchorProof, []*nexttrust.UnauthenticatedCoverageDelta, [][]byte) {
	t.Helper()
	var chain []*nexttrust.AnchorProof
	var deltas []*nexttrust.UnauthenticatedCoverageDelta
	var bodies [][]byte
	for seq := range count {
		var prev *nextwire.RecordRef
		skips := make([]nextwire.RecordRef, 0, bits.Len(uint(seq)))
		if seq > 0 {
			ref := chain[seq-1].Ref()
			prev = &ref
			for n := 1; n <= seq; n *= 2 {
				skips = append(skips, chain[seq-n].Ref())
			}
		}
		wire, id := layoutPack(t, r.Workspace(), nextwire.ScopeID{1}, nextwire.Coverage, byte(seq+1))
		a, _, err := nextwire.DecodeAnchorBody(anchorBody(t, r, g, uint64(seq), prev, skips), limit)
		if err != nil {
			t.Fatal(err)
		}
		a.Coverage = id
		if seq > horizonSeq {
			ref := chain[horizonSeq].Ref()
			a.Horizon = &ref
		}
		body, _, err := nextwire.EncodeAnchorBody(a, limit)
		if err != nil {
			t.Fatal(err)
		}
		cut := anchor(t, g, body, authority)
		payload, err := nextwire.EncodeCoverageDelta(&nextwire.CoverageDelta{Covered: []nextwire.StatementID{{byte(seq + 1)}}, Handles: []nextwire.StatementID{{byte(seq + 10)}}}, nextwire.PayloadBudget{MaxBytes: limit, MaxItems: 4096})
		if err != nil {
			t.Fatal(err)
		}
		delta, err := nexttrust.CheckSuppliedCoverageDelta(cut, wire, payload, limit, nextwire.PayloadBudget{MaxBytes: limit, MaxItems: 4096})
		if err != nil {
			t.Fatal(err)
		}
		chain = append(chain, cut)
		deltas = append(deltas, delta)
		bodies = append(bodies, body)
	}
	return chain, deltas, bodies
}

func TestRetainedCoverageWindowBoundaries(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, r, nil, 1, d[1], d[0])
	chain, deltas, bodies := coverageChain(t, r, g, d[1], 6, 2)
	path := []*nexttrust.AnchorProof{chain[4], chain[3], chain[2]}
	w, err := nexttrust.CheckSameTermCoverageWindow(chain[4], path, 3)
	if err != nil {
		t.Fatal(err)
	}
	assert := func(made *nexttrust.AnchorProof, id nextwire.StatementID, delta *nexttrust.UnauthenticatedCoverageDelta, want nexttrust.CoverageObservation) {
		t.Helper()
		got, err := nexttrust.ObserveSuppliedCoverage(w, made, id, delta)
		if err != nil || got != want {
			t.Fatal(got, err, want)
		}
	}
	assert(chain[0], nextwire.StatementID{2}, nil, nexttrust.CoverageUnknown)
	assert(chain[1], nextwire.StatementID{3}, nil, nexttrust.CoverageAwaitingPayload)
	assert(chain[1], nextwire.StatementID{3}, deltas[2], nexttrust.CoverageListedInSuppliedSuccessor)
	assert(chain[1], nextwire.StatementID{9}, deltas[2], nexttrust.CoverageNotListedInSuppliedSuccessor)
	assert(chain[2], nextwire.StatementID{4}, deltas[3], nexttrust.CoverageListedInSuppliedSuccessor)
	assert(chain[4], nextwire.StatementID{5}, nil, nexttrust.CoveragePendingCurrentAnchor)
	assert(chain[5], nextwire.StatementID{6}, nil, nexttrust.CoverageUnknown)
	if _, err := nexttrust.ObserveSuppliedCoverage(w, chain[1], nextwire.StatementID{3}, deltas[3]); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	if yes, err := nexttrust.ObserveHandledInSuppliedCut(w, deltas[3], nextwire.StatementID{13}); err != nil || !yes {
		t.Fatal(yes, err)
	}
	if yes, err := nexttrust.ObserveHandledInSuppliedCut(w, deltas[2], nextwire.StatementID{13}); err != nil || yes {
		t.Fatal(yes, err)
	}
	if _, err := nexttrust.ObserveHandledInSuppliedCut(w, deltas[1], nextwire.StatementID{11}); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	a, _, err := nextwire.DecodeAnchorBody(bodies[2], limit)
	if err != nil {
		t.Fatal(err)
	}
	a.Snapshot[0] ^= 1
	body, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	fork := anchor(t, g, body, d[1])
	assert(fork, nextwire.StatementID{4}, nil, nexttrust.CoverageForkObserved)
	if _, err := nexttrust.CheckSameTermCoverageWindow(chain[4], path, 2); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal("budget overrun accepted")
	}
	if _, err := nexttrust.CheckSameTermCoverageWindow(chain[4], path[:2], 3); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	if _, err := nexttrust.CheckSameTermCoverageWindow(chain[4], []*nexttrust.AnchorProof{chain[4], chain[2]}, 3); err == nil {
		t.Fatal("skipped predecessor accepted")
	}
	if _, err := nexttrust.CheckSameTermCoverageWindow(chain[4], []*nexttrust.AnchorProof{chain[4], chain[3], fork}, 3); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
}

func TestSuppliedCoverageNeedsExactPackAndShape(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, r, nil, 1, d[1], d[0])
	chain, _, _ := coverageChain(t, r, g, d[1], 2, 0)
	wire, _ := layoutPack(t, r.Workspace(), nextwire.ScopeID{1}, nextwire.Coverage, 2)
	p := []byte{0x82, 0x80, 0x80}
	if _, err := nexttrust.CheckSuppliedCoverageDelta(chain[0], wire, p, limit, nextwire.PayloadBudget{MaxBytes: limit, MaxItems: 4096}); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	if _, err := nexttrust.CheckSuppliedCoverageDelta(chain[1], wire, []byte{0xf6}, limit, nextwire.PayloadBudget{MaxBytes: limit, MaxItems: 4096}); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	// Valid-but-unbound alternate plaintext must remain clearly classified
	// as supplied observation, not proof of authenticated decryption.
	if _, err := nexttrust.CheckSuppliedCoverageDelta(chain[1], wire, p, limit, nextwire.PayloadBudget{MaxBytes: limit, MaxItems: 4096}); err != nil {
		t.Fatal(err)
	}
}
