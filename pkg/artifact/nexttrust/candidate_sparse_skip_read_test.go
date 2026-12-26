package nexttrust_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/bits"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type sparseSignedChain struct {
	authority     testDevice
	grant         *nexttrust.GrantProof
	grantWire     []byte
	refs          []nextwire.RecordRef
	bodies, wires [][]byte
}

// Sign the actual chain independently; only the accepted pin and fetched
// path need verification by the read adapter. No data-plane state here.
func makeSparseSignedChain(t *testing.T, count int) *sparseSignedChain {
	t.Helper()
	d := devices(t, 1)
	authority := p256Device(t)
	root := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	grantRaw, grantRef := signed(t, nextwire.GrantStatement, grantBody(t, root, nil, nextwire.ScopeID{1}, 1, authority), d[0])
	grant, err := nexttrust.CheckGrant(root, nil, grantRef, grantRaw, limit)
	if err != nil {
		t.Fatal(err)
	}
	chain := &sparseSignedChain{authority: authority, grant: grant, grantWire: grantRaw}
	for seq := range count {
		skips := make([]nextwire.RecordRef, 0, bits.Len(uint(seq)))
		var previous *nextwire.RecordRef
		if seq > 0 {
			prev := chain.refs[seq-1]
			previous = &prev
			for power := 1; power <= seq; power *= 2 {
				skips = append(skips, chain.refs[seq-power])
			}
		}
		body := anchorBody(t, root, grant, uint64(seq), previous, skips)
		raw, ref := signed(t, nextwire.AnchorStatement, body, authority)
		chain.refs = append(chain.refs, ref)
		chain.bodies = append(chain.bodies, body)
		chain.wires = append(chain.wires, raw)
	}
	return chain
}

type sparseWireAnchor struct {
	ref nextwire.RecordRef
	raw []byte
}

func (c *sparseSignedChain) anchorAt(i int) sparseWireAnchor {
	return sparseWireAnchor{c.refs[i], c.wires[i]}
}
func (c *sparseSignedChain) greedy(pin, target int) []sparseWireAnchor {
	out := []sparseWireAnchor{c.anchorAt(target)}
	for target > pin {
		target -= 1 << (bits.Len(uint(target-pin)) - 1)
		out = append(out, c.anchorAt(target))
	}
	return out
}

type sparsePathFixture struct {
	base      *nexttrust.CandidateFixtureOCIReader
	directory *nexttrust.CandidateKnownAnchorDirectory
	grant     nexttrust.CandidateFixtureLocator
	registry  *fixtureOCIRegistry
	bindings  []nexttrust.CandidateOCIRootBinding
}

func newSparsePathFixture(t *testing.T, c *sparseSignedChain, anchors []sparseWireAnchor) *sparsePathFixture {
	t.Helper()
	bundles := []nexttrust.CandidateFixtureBundle{{Role: nexttrust.CandidateFixtureGrantRecord, Owner: c.grant.Ref(), Objects: [][]byte{c.grantWire, c.authority.wire}}}
	for i := range anchors {
		a := &anchors[i]
		bundles = append(bundles, nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureAnchorControl, Owner: a.ref, Objects: [][]byte{a.raw}})
	}
	_, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 66, MaxObjects: 67, MaxBytes: 2 << 20})
	if err != nil {
		t.Fatal(err)
	}
	reg, bindings := fixtureOCIRegistryFor(t, &candidateBuilt{bundles: bundles, locators: locs}, fixtureOCIOptions{})
	server := httptest.NewServer(reg)
	t.Cleanup(server.Close)
	base, err := nextfixtureoci.NewLocalReader(strings.TrimPrefix(server.URL, "http://"), testControlRepo, testDataRepo, bindings, nexttrust.CandidateOCIBudget{MaxRoots: 66, MaxManifestBytes: 1 << 20, MaxObjectsPerRoot: 8})
	if err != nil {
		t.Fatal(err)
	}
	directory, err := nexttrust.NewCandidateKnownAnchorDirectory(locs[1:], 65)
	if err != nil {
		t.Fatal(err)
	}
	return &sparsePathFixture{bindings: bindings, base: base, directory: directory, grant: locs[0], registry: reg}
}
func (f *sparsePathFixture) read(t *testing.T, pin *nexttrust.AnchorProof, target sparseWireAnchor, seq uint64) (*nexttrust.CandidateSparseSkipObservation, error) {
	t.Helper()
	return nexttrust.ReadCandidateSparseSameTermPath(t.Context(), f.base, pin, &f.grant, f.directory, &target.ref, seq, limit)
}

func TestCandidateSparseActualSameTermPathFetchCounts(t *testing.T) {
	t.Parallel()
	const pinSeq = 17
	c := makeSparseSignedChain(t, pinSeq+1001)
	pin, err := nexttrust.CheckAnchor(c.grant, c.refs[pinSeq], c.wires[pinSeq], c.authority.wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []int{0, 1, 2, 3, 63, 64, 65, 1000} {
		t.Run(fmt.Sprint(k), func(t *testing.T) {
			t.Parallel()
			target := pinSeq + k
			path := c.greedy(pinSeq, target)
			f := newSparsePathFixture(t, c, path)
			got, e := f.read(t, pin, c.anchorAt(target), uint64(target))
			relation := nexttrust.DescendsFromPin
			if k == 0 {
				relation = nexttrust.SameStatement
			}
			if e != nil || got.Relation != relation || got.PinSequence != pinSeq || got.TargetSequence != uint64(target) || got.SignedAnchorReads != len(path) || len(path) > bits.Len(uint(k))+1 {
				t.Fatal(got, e, len(path))
			}
			m, b, other := f.registry.counts()
			if m != len(path)+1 || b != len(path)+2 || other != 0 {
				t.Fatal("non-sparse actual fetch", m, b, other, len(path))
			}
			t.Logf("k=%d signed Anchor records=%d actual GET %d manifests/%d blobs (one exact Grant + authority card separately)", k, len(path), m, b)
		})
	}
}

func TestCandidateSparseActualPathRejectsMissingOrWrongLinkAndClassifiesFork(t *testing.T) {
	t.Parallel()
	const pinSeq = 1
	c := makeSparseSignedChain(t, 67)
	pin, err := nexttrust.CheckAnchor(c.grant, c.refs[pinSeq], c.wires[pinSeq], c.authority.wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	path := c.greedy(pinSeq, 66)
	indexFixture := newSparsePathFixture(t, c, path)
	locators := make([]nexttrust.CandidateFixtureLocator, 0, len(path))
	for i := range indexFixture.bindings {
		if loc := indexFixture.bindings[i].Locator; loc.Role == nexttrust.CandidateFixtureAnchorControl {
			locators = append(locators, loc)
		}
	}
	if got, e := nexttrust.NewCandidateKnownAnchorDirectory(locators, len(locators)-1); got != nil || e == nil {
		t.Fatal("undersized local directory budget", got, e)
	}
	if got, e := nexttrust.NewCandidateKnownAnchorDirectory(append(locators, locators[0]), 65); got != nil || e == nil {
		t.Fatal("duplicate record locator", got, e)
	}
	malformed := locators[0]
	malformed.Root[0] ^= 1
	if got, e := nexttrust.NewCandidateKnownAnchorDirectory([]nexttrust.CandidateFixtureLocator{malformed}, 65); got != nil || e == nil {
		t.Fatal("wrong exact root address", got, e)
	}
	if got, e := nexttrust.NewCandidateKnownAnchorDirectory([]nexttrust.CandidateFixtureLocator{indexFixture.grant}, 65); got != nil || e == nil {
		t.Fatal("Grant locator in Anchor directory", got, e)
	}
	missing := newSparsePathFixture(t, c, []sparseWireAnchor{path[0], path[len(path)-1]})
	if got, e := missing.read(t, pin, path[0], 66); got != nil || e == nil {
		t.Fatal("missing intermediate treated as valid/fork", got, e)
	}
	partial := newSparsePathFixture(t, c, path)
	var missingManifest string
	for i := range partial.bindings {
		b := &partial.bindings[i]
		if b.Locator.Owner == path[1].ref {
			missingManifest = "/v2/" + testControlRepo + "/manifests/sha256:" + hex.EncodeToString(b.Manifest[:])
			break
		}
	}
	partial.registry.mu.Lock()
	_, ok := partial.registry.responses[missingManifest]
	delete(partial.registry.responses, missingManifest)
	partial.registry.mu.Unlock()
	if !ok {
		t.Fatal("expected actual intermediate manifest")
	}
	if got, e := partial.read(t, pin, path[0], 66); got != nil || e == nil {
		t.Fatal("missing actual signed link treated as valid/fork", got, e)
	}
	grantMissing := newSparsePathFixture(t, c, path)
	grantHash := sha256.Sum256(c.grantWire)
	grantPath := "/v2/" + testControlRepo + "/blobs/sha256:" + hex.EncodeToString(grantHash[:])
	grantMissing.registry.mu.Lock()
	_, ok = grantMissing.registry.responses[grantPath]
	delete(grantMissing.registry.responses, grantPath)
	grantMissing.registry.mu.Unlock()
	if !ok {
		t.Fatal("expected exact actual Grant blob")
	}
	if got, e := grantMissing.read(t, pin, path[0], 66); got != nil || e == nil {
		t.Fatal("cached Grant proof alone accepted instead of missing actual record", got, e)
	}
	// A distinct valid envelope of the exact pin statement cannot replace
	// the precise linked object, and is never a fork on its own.
	altWire, altRef := signed(t, nextwire.AnchorStatement, c.bodies[pinSeq], c.authority)
	if altRef.Statement != pin.Ref().Statement || altRef.Object == pin.Ref().Object {
		t.Fatal("expected distinct valid envelope")
	}
	alt, err := nexttrust.CheckAnchor(c.grant, altRef, altWire, c.authority.wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	f := newSparsePathFixture(t, c, path)
	if got, e := f.read(t, alt, path[0], 66); e != nil || got.Relation != nexttrust.DescendsFromPin {
		t.Fatal(got, e)
	}
	replaced := append([]sparseWireAnchor(nil), path...)
	replaced[len(replaced)-1] = sparseWireAnchor{altRef, altWire}
	f = newSparsePathFixture(t, c, replaced)
	if got, e := f.read(t, pin, path[0], 66); got != nil || e == nil {
		t.Fatal("exact linked object substitution treated as valid/fork", got, e)
	}
	f = newSparsePathFixture(t, c, []sparseWireAnchor{{altRef, altWire}})
	if got, e := f.read(t, pin, sparseWireAnchor{altRef, altWire}, pinSeq); e != nil || got.Relation != nexttrust.SameStatement {
		t.Fatal(got, e)
	}
	// Signed different statement at the exact pin position is a fork only
	// when the actual linked path reaches that statement's sequence.
	body, _, err := nextwire.DecodeAnchorBody(c.bodies[pinSeq], limit)
	if err != nil {
		t.Fatal(err)
	}
	body.Snapshot = nextwire.ObjectID{99}
	wire, _, err := nextwire.EncodeAnchorBody(body, limit)
	if err != nil {
		t.Fatal(err)
	}
	forkWire, forkRef := signed(t, nextwire.AnchorStatement, wire, c.authority)
	fork, err := nexttrust.CheckAnchor(c.grant, forkRef, forkWire, c.authority.wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	f = newSparsePathFixture(t, c, path)
	if got, e := f.read(t, fork, path[0], 66); e != nil || got.Relation != nexttrust.ForkAtPin {
		t.Fatal(got, e)
	}
	// Valid signed target deliberately points its greedy skip to a real
	// signed Anchor at the wrong sequence. Link failure is not a fork.
	bad, _, err := nextwire.DecodeAnchorBody(c.bodies[66], limit)
	if err != nil {
		t.Fatal(err)
	}
	bad.Keys.Skips[6] = c.refs[3] // expected sequence 2, not 3.
	raw, _, err := nextwire.EncodeAnchorBody(bad, limit)
	if err != nil {
		t.Fatal(err)
	}
	badWire, badRef := signed(t, nextwire.AnchorStatement, raw, c.authority)
	f = newSparsePathFixture(t, c, []sparseWireAnchor{{badRef, badWire}, c.anchorAt(3), c.anchorAt(1)})
	if got, e := f.read(t, pin, sparseWireAnchor{badRef, badWire}, 66); got != nil || e == nil {
		t.Fatal("wrong actual signed greedy link accepted/fork", got, e)
	}
	if got, e := nexttrust.ReadCandidateSparseSameTermPath(t.Context(), f.base, pin, &f.grant, f.directory, &badRef, 65, limit); got != nil || e == nil {
		t.Fatal("caller target sequence trusted", got, e)
	}
}
