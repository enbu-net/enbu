package nexttrust_test

import (
	"crypto/sha256"
	"encoding/hex"
	"math/bits"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type sparseHandoverSigned struct {
	root    *nexttrust.RootProof
	old     *sparseSignedChain
	signers []testDevice
}

func makeSparseHandoverSigned(t *testing.T) sparseHandoverSigned {
	t.Helper()
	d := devices(t, 4)
	root := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false), rootSigner(d[3], true)}, d[0])
	gw, gr := signed(t, nextwire.GrantStatement, grantBody(t, root, nil, nextwire.ScopeID{1}, 1, d[1]), d[0])
	g, err := nexttrust.CheckGrant(root, nil, gr, gw, limit)
	if err != nil {
		t.Fatal(err)
	}
	c := &sparseSignedChain{authority: d[1], grant: g, grantWire: gw}
	for seq := range 71 {
		skips := make([]nextwire.RecordRef, 0, bits.Len(uint(seq)))
		var previous *nextwire.RecordRef
		if seq > 0 {
			prev := c.refs[seq-1]
			previous = &prev
			for k := 1; k <= seq; k *= 2 {
				skips = append(skips, c.refs[seq-k])
			}
		}
		b := anchorBody(t, root, g, uint64(seq), previous, skips)
		w, r := signed(t, nextwire.AnchorStatement, b, d[1])
		c.refs = append(c.refs, r)
		c.bodies = append(c.bodies, b)
		c.wires = append(c.wires, w)
	}
	return sparseHandoverSigned{root: root, old: c, signers: d}
}
func (s *sparseHandoverSigned) normal(t *testing.T, prior *nexttrust.GrantProof, term uint64, base nextwire.RecordRef, signer testDevice) (*nexttrust.GrantProof, nexttrust.CandidateFixtureBundle) {
	t.Helper()
	prev := prior.Ref()
	g := &nextwire.Grant{Workspace: s.root.Workspace(), Scope: nextwire.ScopeID{1}, Root: s.root.Ref(), Previous: &prev, Term: term, Authority: s.signers[2].id, Base: &base}
	body, _, err := nextwire.EncodeGrantBody(g, limit)
	if err != nil {
		t.Fatal(err)
	}
	wire, ref := signed(t, nextwire.GrantStatement, body, signer)
	proof, err := nexttrust.CheckGrant(s.root, prior, ref, wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	return proof, nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureGrantRecord, Owner: ref, Objects: [][]byte{wire, s.signers[2].wire}}
}

type sparseHandoverReadFixture struct {
	transport   *nexttrust.CandidateFixtureOCIReader
	directory   *nexttrust.CandidateKnownAnchorDirectory
	pinnedGrant nexttrust.CandidateFixtureLocator
	successors  []nexttrust.CandidateFixtureLocator
	first       nextwire.RecordRef
	registry    *fixtureOCIRegistry
}

func (s *sparseHandoverSigned) fixture(t *testing.T, successors []nexttrust.CandidateFixtureBundle, current *nexttrust.GrantProof, oldPath []sparseWireAnchor, prev nextwire.RecordRef) *sparseHandoverReadFixture {
	t.Helper()
	firstWire, firstRef := signed(t, nextwire.AnchorStatement, anchorBody(t, s.root, current, 0, &prev, []nextwire.RecordRef{}), s.signers[2])
	bundles := []nexttrust.CandidateFixtureBundle{{Role: nexttrust.CandidateFixtureGrantRecord, Owner: s.old.grant.Ref(), Objects: [][]byte{s.old.grantWire, s.old.authority.wire}}}
	bundles = append(bundles, successors...)
	controlOffset := len(bundles)
	bundles = append(bundles, nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureAnchorControl, Owner: firstRef, Objects: [][]byte{firstWire}})
	seen := map[nextwire.RecordRef]bool{}
	for i := range oldPath {
		p := &oldPath[i]
		if !seen[p.ref] {
			bundles = append(bundles, nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureAnchorControl, Owner: p.ref, Objects: [][]byte{p.raw}})
			seen[p.ref] = true
		}
	}
	_, locators, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 140, MaxObjects: 150, MaxBytes: 4 << 20})
	if err != nil {
		t.Fatal(err)
	}
	reg, bindings := fixtureOCIRegistryFor(t, &candidateBuilt{bundles: bundles, locators: locators}, fixtureOCIOptions{})
	server := httptest.NewServer(reg)
	t.Cleanup(server.Close)
	reader, err := nextfixtureoci.NewLocalReader(strings.TrimPrefix(server.URL, "http://"), testControlRepo, testDataRepo, bindings, nexttrust.CandidateOCIBudget{MaxRoots: 140, MaxManifestBytes: 1 << 20, MaxObjectsPerRoot: 8})
	if err != nil {
		t.Fatal(err)
	}
	directory, err := nexttrust.NewCandidateKnownAnchorDirectory(locators[controlOffset:], 130)
	if err != nil {
		t.Fatal(err)
	}
	return &sparseHandoverReadFixture{transport: reader, directory: directory, pinnedGrant: locators[0], successors: locators[1:controlOffset], first: firstRef, registry: reg}
}
func (f *sparseHandoverReadFixture) read(t *testing.T, pin *nexttrust.AnchorProof) (*nexttrust.CandidateSparseHandoverObservation, error) {
	t.Helper()
	return nexttrust.ReadCandidateSparseNormalHandover(t.Context(), f.transport, pin, &f.pinnedGrant, f.successors, f.directory, f.first, 64, limit)
}
func (s *sparseHandoverSigned) pin(t *testing.T, n int) *nexttrust.AnchorProof {
	t.Helper()
	p, err := nexttrust.CheckAnchor(s.old.grant, s.old.refs[n], s.old.wires[n], s.old.authority.wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCandidateSparseNormalHandoverActualPaths(t *testing.T) {
	t.Parallel()
	s := makeSparseHandoverSigned(t)
	const pinSeq, baseSeq, prevSeq = 3, 65, 70
	pin := s.pin(t, pinSeq)
	// An intermediate normal device-signed Grant that
	// never created an Anchor, and a later Grant with nonconsecutive term.
	inter, ib := s.normal(t, s.old.grant, 4, s.old.refs[baseSeq], s.signers[0])
	current, cb := s.normal(t, inter, 9, s.old.refs[baseSeq], s.signers[0])
	path := append(s.old.greedy(pinSeq, baseSeq), s.old.greedy(baseSeq, prevSeq)...)
	f := s.fixture(t, []nexttrust.CandidateFixtureBundle{ib, cb}, current, path, s.old.refs[prevSeq])
	got, err := f.read(t, pin)
	// The common exact base is fetched once. One actual first Anchor +
	// old union path: six base→pin, three previous→base, shared base.
	wantAnchors := len(s.old.greedy(pinSeq, baseSeq)) + len(s.old.greedy(baseSeq, prevSeq))
	if err != nil || got.Relation != nexttrust.NormalHandoverLink || got.OldTerm != 1 || got.NewTerm != 9 || got.BaseSequence != baseSeq || got.PreviousSequence != prevSeq || got.VerifiedGrantReads != 3 || got.VerifiedAnchorReads != wantAnchors {
		t.Fatal(got, err, wantAnchors)
	}
	m, b, other := f.registry.counts()
	if m != wantAnchors+3 || b != wantAnchors+5 || other != 0 {
		t.Fatal(m, b, other)
	}
	t.Logf("normal handover term1→4(no Anchor)→9 old pin=%d base=%d previous=%d signed Grant=%d Anchor=%d GET %d manifests/%d blobs", pinSeq, baseSeq, prevSeq, got.VerifiedGrantReads, got.VerifiedAnchorReads, m, b)

	// Same exact previous/base uses the already verified record, and
	// no later old-term record exists in this separate fixture.
	f = s.fixture(t, []nexttrust.CandidateFixtureBundle{ib, cb}, current, s.old.greedy(pinSeq, baseSeq), s.old.refs[baseSeq])
	got, err = f.read(t, pin)
	if err != nil || got.Relation != nexttrust.NormalHandoverLink || got.PreviousSequence != baseSeq || got.VerifiedAnchorReads != len(s.old.greedy(pinSeq, baseSeq))+1 {
		t.Fatal(got, err)
	}
	m, b, other = f.registry.counts()
	if m != got.VerifiedAnchorReads+3 || b != got.VerifiedAnchorReads+5 || other != 0 {
		t.Fatal(m, b, other)
	}
}

func TestCandidateSparseNormalHandoverActualNeedsReviewAndExactChain(t *testing.T) {
	t.Parallel()
	s := makeSparseHandoverSigned(t)
	pin := s.pin(t, 3)
	// Signed recovery-only intermediate Grant with no Anchor cannot be
	// hidden merely because the final Grant has a valid device signature.
	inter, ib := s.normal(t, s.old.grant, 4, s.old.refs[65], s.signers[3])
	current, cb := s.normal(t, inter, 9, s.old.refs[65], s.signers[0])
	path := append(s.old.greedy(3, 65), s.old.greedy(65, 70)...)
	f := s.fixture(t, []nexttrust.CandidateFixtureBundle{ib, cb}, current, path, s.old.refs[70])
	if got, e := f.read(t, pin); e != nil || got.Relation != nexttrust.HandoverReviewRequired {
		t.Fatal(got, e)
	}
	omitted := *f
	omitted.successors = f.successors[1:]
	if got, e := omitted.read(t, pin); got != nil || e == nil {
		t.Fatal("omitted intermediate", got, e)
	}
	reordered := *f
	reordered.successors = []nexttrust.CandidateFixtureLocator{f.successors[1], f.successors[0]}
	if got, e := reordered.read(t, pin); got != nil || e == nil {
		t.Fatal("reordered intermediate", got, e)
	}
	// Exact actual Grant is gone, even though its locator and later Grant
	// remain; no stale supplied signature proof may replace that object.
	hash := sha256.Sum256(ib.Objects[0])
	blob := "/v2/" + testControlRepo + "/blobs/sha256:" + hex.EncodeToString(hash[:])
	f.registry.mu.Lock()
	_, exists := f.registry.responses[blob]
	delete(f.registry.responses, blob)
	f.registry.mu.Unlock()
	if !exists {
		t.Fatal("missing fixture Grant")
	}
	if got, e := f.read(t, pin); got != nil || e == nil {
		t.Fatal("missing intermediate object", got, e)
	}
	// A base older than our pin is a review, not a successful new pin.
	current, cb = s.normal(t, s.old.grant, 10, s.old.refs[1], s.signers[0])
	f = s.fixture(t, []nexttrust.CandidateFixtureBundle{cb}, current, s.old.greedy(1, 70), s.old.refs[70])
	if got, e := f.read(t, pin); e != nil || got.Relation != nexttrust.HandoverReviewRequired || got.BaseSequence != 1 {
		t.Fatal(got, e)
	}
	// A signed old base is not enough when the exact previous path is
	// absent or behind it, and neither failure is a fork report.
	current, cb = s.normal(t, s.old.grant, 11, s.old.refs[65], s.signers[0])
	f = s.fixture(t, []nexttrust.CandidateFixtureBundle{cb}, current, s.old.greedy(3, 65), s.old.refs[70])
	if got, e := f.read(t, pin); got != nil || e == nil {
		t.Fatal("missing previous path", got, e)
	}
	f = s.fixture(t, []nexttrust.CandidateFixtureBundle{cb}, current, append(s.old.greedy(3, 65), s.old.anchorAt(60)), s.old.refs[60])
	if got, e := f.read(t, pin); got != nil || e == nil {
		t.Fatal("previous behind signed base", got, e)
	}
}
func TestCandidateSparseNormalHandoverActualForkAtPin(t *testing.T) {
	t.Parallel()
	s := makeSparseHandoverSigned(t)
	body, _, err := nextwire.DecodeAnchorBody(s.old.bodies[3], limit)
	if err != nil {
		t.Fatal(err)
	}
	body.Snapshot = nextwire.ObjectID{33}
	raw, _, err := nextwire.EncodeAnchorBody(body, limit)
	if err != nil {
		t.Fatal(err)
	}
	forkW, forkRef := signed(t, nextwire.AnchorStatement, raw, s.old.authority)
	fork, err := nexttrust.CheckAnchor(s.old.grant, forkRef, forkW, s.old.authority.wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	current, cb := s.normal(t, s.old.grant, 6, s.old.refs[65], s.signers[0])
	path := append(s.old.greedy(3, 65), s.old.greedy(65, 70)...)
	f := s.fixture(t, []nexttrust.CandidateFixtureBundle{cb}, current, path, s.old.refs[70])
	if got, e := f.read(t, fork); e != nil || got.Relation != nexttrust.HandoverForkAtPin {
		t.Fatal(got, e)
	}
}
