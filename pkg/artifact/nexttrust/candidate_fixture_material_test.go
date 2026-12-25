package nexttrust_test

import (
	"bytes"
	"crypto/sha512"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type materialFixtureSetup struct {
	root    *nexttrust.RootProof
	anchor  *nextwire.Anchor
	ref     nextwire.RecordRef
	bundles []nexttrust.CandidateFixtureBundle
	device  testDevice
	pair    *age.KeyPair
	key     []byte
	options candidateOptions
}

const materialPackLimit = int(nextwire.MaterialChunkBytes) + 512

func fixtureMaterialPack(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, dek, plain []byte, nonce byte) ([]byte, nextwire.ObjectID) {
	t.Helper()
	aad := fixtureEncode(t, []any{"enbu.pack", uint64(1), r.Workspace(), scope, nextwire.Material})
	key := fixtureKey(t, dek, append([]byte("enbu.pack.xchacha.v1"), aad...))
	wire, id, err := nextwire.EncodePack(r.Workspace(), scope, nextwire.Material, fixtureXSeal(t, key, aad, plain, nonce), materialPackLimit)
	if err != nil {
		t.Fatal(err)
	}
	return wire, id
}
func fixtureMaterialScenario(t *testing.T, s *materialFixtureSetup) candidateBuilt {
	t.Helper()
	a := make([]byte, int(nextwire.MaterialChunkBytes))
	for i := range a {
		a[i] = byte(i*17 + 3)
	}
	tail := []byte{0, 255, 1, 0, 2, 254, 3, 4, 5, 0, 0, 6, 7, 8, 9, 10, 11}
	fullHash := sha512.New384()
	_, _ = fullHash.Write(a)
	_, _ = fullHash.Write(a)
	_, _ = fullHash.Write(tail)
	var full artifact.Digest
	copy(full[:], fullHash.Sum(nil))
	rangeBytes := append(bytes.Clone(a[len(a)-2:]), a[:3]...)
	ranged := artifact.Digest(sha512.Sum384(rangeBytes))
	dek := bytes.Repeat([]byte{32}, 32)
	scope := s.anchor.Scope
	packScope := scope
	if s.options.wrongMaterialScope {
		packScope = nextwire.ScopeID{9}
	}
	p, id := fixtureMaterialPack(t, s.root, packScope, dek, a, 77)
	q, other := fixtureMaterialPack(t, s.root, scope, dek, tail, 78)
	size := 2*nextwire.MaterialChunkBytes + uint64(len(tail))
	blob := &nextwire.BlobMaterial{Size: size, SHA384: full, DEK: dek, Chunks: []nextwire.ObjectID{id, id, other}}
	if s.options.wrongMaterialKey {
		blob.DEK = bytes.Repeat([]byte{33}, 32)
	}
	if s.options.wrongMaterialDigest {
		blob.SHA384[0] ^= 1
	}
	if s.options.wrongMaterialSize {
		blob.Size++
	}
	value := replayValue("binary")
	value.Material = nextwire.ArtifactMaterial{Blob: blob}
	creation := nextwire.Creation{Anchor: s.ref, Nonce: artifact.ID{21}}
	aid := nextwire.CreatedArtifactID(creation)
	commit, ref := fixtureWrite(t, s.root, scope, s.ref, s.device, s.key, 79, nextwire.Edit{Artifact: aid, Create: &creation, Observed: []nextwire.VersionID{}, Value: value})
	if s.options.omitMaterialChunk {
		// Same ciphertext exists in another exact root, never a fallback.
		s.bundles[3].Objects = append(s.bundles[3].Objects, p)
	} else {
		commit.Objects = append(commit.Objects, p)
	}
	commit.Objects = append(commit.Objects, q)
	s.bundles = append(s.bundles, commit)
	bundles := s.bundles
	v := nextwire.VersionID{Artifact: aid, Commit: ref.Statement}
	if s.options.cut {
		successor := fixtureCut(t, s.root, s.anchor, s.ref, s.device, s.key, []nextwire.SnapshotCandidate{{Version: v, Value: value, Author: s.device.id}}, []nextwire.StatementID{ref.Statement}, s.options)
		successor[1].Objects = append(successor[1].Objects, p, q)
		bundles = append(bundles, successor...)
	}
	reader, loc, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 16, MaxObjects: 64, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	var cut *nexttrust.CandidateFixtureCut
	if s.options.cut {
		cut = &nexttrust.CandidateFixtureCut{Anchor: loc[6], Snapshot: loc[7], Coverage: loc[8]}
	}
	return candidateBuilt{reader: reader, bundles: bundles, locators: loc, in: nexttrust.CandidateFixtureInput{Genesis: loc[0].Owner, Root: loc[0], Grant: loc[1], Anchor: loc[2], Snapshot: loc[3], Commits: loc[5:6], Cut: cut, Device: s.device.id, Identity: s.pair.Identity}, materialVersion: v, materialFull: full, materialRange: ranged, materialSize: size}
}
func materialBudgetForTest() nexttrust.CandidateFixtureBudget {
	b := candidateBudget
	b.Material = nexttrust.CandidateFixtureMaterialBudget{MaxRequests: 2, MaxChunks: 8, MaxFetchedBytes: 32 << 20, MaxPackBytes: materialPackLimit}
	return b
}
func materialFull(v nextwire.VersionID) nexttrust.CandidateFixtureMaterialRequest {
	return nexttrust.CandidateFixtureMaterialRequest{Version: v, Mode: nexttrust.CandidateMaterialFull}
}
func materialRange(v nextwire.VersionID) nexttrust.CandidateFixtureMaterialRequest {
	return nexttrust.CandidateFixtureMaterialRequest{Version: v, Mode: nexttrust.CandidateMaterialRange, Offset: nextwire.MaterialChunkBytes - 2, Length: 5}
}
func TestCandidateMaterialFullAndCrossChunkRangeRepeatedDigest(t *testing.T) {
	t.Parallel()
	f := buildCandidateFixture(t, candidateOptions{material: true})
	f.in.MaterialReads = []nexttrust.CandidateFixtureMaterialRequest{materialFull(f.materialVersion), materialRange(f.materialVersion)}
	reader, r := newFixtureOCIReader(t, &f, fixtureOCIOptions{})
	out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, &f.in, materialBudgetForTest())
	if err != nil || out == nil || len(out.MaterialReads) != 2 {
		t.Fatal(out, err)
	}
	full, span := out.MaterialReads[0], out.MaterialReads[1]
	if full.Digest != f.materialFull || full.VerifiedBytes != f.materialSize || full.FetchedChunkBytes != f.materialSize || full.FetchedChunks != 3 || full.Mode != nexttrust.CandidateMaterialFull {
		t.Fatal(full)
	}
	if span.Digest != f.materialRange || span.VerifiedBytes != 5 || span.FetchedChunkBytes != 2*nextwire.MaterialChunkBytes || span.FetchedChunks != 2 || span.Mode != nexttrust.CandidateMaterialRange {
		t.Fatal(span)
	}
	m, b, other := r.counts()
	f.in.MaterialReads = nil
	if meta, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, &f.in, candidateBudget); err != nil || meta.ViewDigest != out.ViewDigest || len(meta.MaterialReads) != 0 {
		t.Fatal(meta, err)
	}
	m2, b2, other2 := r.counts()
	if m2 != 2*m || b-(b2-b) != 5 || other != 0 || other2 != 0 {
		t.Fatal(m, b, m2, b2, other, other2)
	}
	t.Logf("full + range requested 5 additional exact blob GETs; no material GET during routine replay")
}
func TestCandidateMaterialMissingIntroducingChunkAndExplicitRetainedRoot(t *testing.T) {
	t.Parallel()
	f := buildCandidateFixture(t, candidateOptions{material: true, omitMaterialChunk: true, cut: true})
	out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
	if err != nil || out == nil || out.CheckedSuccessor == nil || len(out.MaterialReads) != 0 {
		t.Fatal(out, err)
	}
	req := materialFull(f.materialVersion)
	f.in.MaterialReads = []nexttrust.CandidateFixtureMaterialRequest{req}
	if out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, materialBudgetForTest()); out != nil || !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
		t.Fatal(out, err)
	}
	req.Source = nexttrust.CandidateMaterialSuccessorRoot
	f.in.MaterialReads[0] = req
	out, err = nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, materialBudgetForTest())
	if err != nil || out == nil || out.MaterialReads[0].Digest != f.materialFull || out.MaterialReads[0].Source != nexttrust.CandidateMaterialSuccessorRoot {
		t.Fatal(out, err)
	}
}
func TestCandidateMaterialRejectsWrongKeySizeScopeAndFullDigest(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		opt  candidateOptions
		want error
	}{
		{"wrong DEK", candidateOptions{material: true, wrongMaterialKey: true}, nil},
		{"wrong last length", candidateOptions{material: true, wrongMaterialSize: true}, nexttrust.ErrReference},
		{"wrong scope", candidateOptions{material: true, wrongMaterialScope: true}, nexttrust.ErrLink},
		{"wrong full digest", candidateOptions{material: true, wrongMaterialDigest: true}, nexttrust.ErrCandidateMaterialDigest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := buildCandidateFixture(t, c.opt)
			f.in.MaterialReads = []nexttrust.CandidateFixtureMaterialRequest{materialFull(f.materialVersion)}
			if out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, materialBudgetForTest()); out != nil || err == nil || c.want != nil && !errors.Is(err, c.want) {
				t.Fatal(out, err)
			}
			if c.opt.wrongMaterialDigest {
				f.in.MaterialReads[0] = materialRange(f.materialVersion)
				out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, materialBudgetForTest())
				if err != nil || out == nil || out.MaterialReads[0].Mode != nexttrust.CandidateMaterialRange || out.MaterialReads[0].Digest != f.materialRange {
					t.Fatal(out, err)
				}
			}
		})
	}
}
func TestCandidateMaterialBudgetAndNonLiveSelection(t *testing.T) {
	t.Parallel()
	f := buildCandidateFixture(t, candidateOptions{material: true})
	f.in.MaterialReads = []nexttrust.CandidateFixtureMaterialRequest{materialFull(f.materialVersion)}
	b := materialBudgetForTest()
	b.Material.MaxChunks = 2
	if out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, b); out != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(out, err)
	}
	b = materialBudgetForTest()
	b.Material.MaxFetchedBytes = f.materialSize - 1
	if out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, b); out != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(out, err)
	}
	f.in.MaterialReads[0].Version.Commit[0] ^= 1
	if out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, materialBudgetForTest()); out != nil || !errors.Is(err, nexttrust.ErrCandidateMaterialUnavailable) {
		t.Fatal(out, err)
	}
}

func TestCandidateMaterialInlineAlreadyAuthenticatedNoChunkGET(t *testing.T) {
	t.Parallel()
	f := buildCandidateFixture(t, candidateOptions{})
	var candidate *nextwire.SnapshotCandidate
	for i := range f.expected {
		if f.expected[i].Value != nil {
			candidate = &f.expected[i]
			break
		}
	}
	if candidate == nil {
		t.Fatal("no inline candidate")
	}
	raw := candidate.Value.Material.Inline
	f.in.MaterialReads = []nexttrust.CandidateFixtureMaterialRequest{materialFull(candidate.Version), {Version: candidate.Version, Mode: nexttrust.CandidateMaterialRange, Offset: 1, Length: 2}}
	reader, r := newFixtureOCIReader(t, &f, fixtureOCIOptions{})
	out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, &f.in, materialBudgetForTest())
	if err != nil || out == nil || len(out.MaterialReads) != 2 || out.MaterialReads[0].Digest != artifact.Digest(sha512.Sum384(raw)) || out.MaterialReads[1].Digest != artifact.Digest(sha512.Sum384(raw[1:3])) || out.MaterialReads[0].FetchedChunks != 0 || out.MaterialReads[1].FetchedChunks != 0 {
		t.Fatal(out, err)
	}
	m, b, other := r.counts()
	f.in.MaterialReads = nil
	if _, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, &f.in, candidateBudget); err != nil {
		t.Fatal(err)
	}
	m2, b2, other2 := r.counts()
	if m2 != 2*m || b2 != 2*b || other != 0 || other2 != 0 {
		t.Fatal(m, b, m2, b2, other, other2)
	}
}
