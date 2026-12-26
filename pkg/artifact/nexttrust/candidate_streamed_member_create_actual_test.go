//go:build fixture

package nexttrust_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

type streamedCreateSpool struct {
	path        string
	objects     []nextwire.ObjectID
	puts, reads int
}

func (s *streamedCreateSpool) file(id nextwire.ObjectID) string {
	return filepath.Join(s.path, hex.EncodeToString(id[:]))
}
func (s *streamedCreateSpool) PutMaterial(ctx context.Context, id nextwire.ObjectID, raw []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if nextwire.ObjectID(sha256.Sum256(raw)) != id {
		return nexttrust.ErrReference
	}
	if err := os.WriteFile(s.file(id), raw, 0o600); err != nil {
		return err
	}
	s.objects = append(s.objects, id)
	s.puts++
	return nil
}
func (s *streamedCreateSpool) ReadMaterial(ctx context.Context, id nextwire.ObjectID, limit int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	s.reads++
	f, err := os.Open(s.file(id))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, int64(limit)+1))
}

// Tamper only in the synthetic fixture at the actual post-sign boundary.
type streamedCreateHookSigner struct {
	signing.Signer
	after func() error
	calls int
}

func (s *streamedCreateHookSigner) Sign(domain string, body []byte) ([]byte, error) {
	s.calls++
	sig, err := s.Signer.Sign(domain, body)
	if err == nil {
		err = s.after()
	}
	return sig, err
}

func streamedMemberCreates() []nexttrust.CandidateStreamedMemberCreate {
	dataA := bytes.Repeat([]byte{0x53, 0x02, 0xff}, int(nextwire.MaterialChunkBytes/3)+1)
	dataB := bytes.Repeat([]byte{0x72}, 8193)
	return []nexttrust.CandidateStreamedMemberCreate{
		{Metadata: nextwire.Metadata{Name: "synthetic A", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Size: uint64(len(dataA)), Reader: bytes.NewReader(dataA)},
		{Metadata: nextwire.Metadata{Name: "synthetic B", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Size: uint64(len(dataB)), Reader: bytes.NewReader(dataB)},
	}
}
func TestCandidateStreamedOwnMemberCreateActualPrepare(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeriesMode(t, true)
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	reader, readerPair := scaleWriterAdmitOwnIdentity(t, st, 1, 203)
	writer, writerPair := scaleWriterAdmitOwnIdentity(t, st, 2, 204)
	x.f.budget.MaxChunks = 8
	x.f.budget.MaxMaterialBytes = 16 << 20
	x.f.budget.MaxPlanBytes = 20 << 20
	x.f.budget.Fixture.Material.MaxRequests = 4
	x.f.budget.Fixture.Material.MaxChunks = 8
	x.f.budget.Fixture.Material.MaxFetchedBytes = 16 << 20
	b := nexttrust.CandidateCreationBudget(x.f.budget)
	oci := nexttrust.CandidateOCIBudget{MaxRoots: 1, MaxManifestBytes: 1 << 20, MaxObjectsPerRoot: 128}
	ws := &memberWriterCountingSigner{Signer: writer.signer}
	rs := &memberWriterCountingSigner{Signer: reader.signer}
	reject := func(in *nexttrust.CandidateScaleMemberWriterInput, signer *memberWriterCountingSigner, req []nexttrust.CandidateStreamedMemberCreate, budget nexttrust.CandidateCreationBudget, ob nexttrust.CandidateOCIBudget, stageAllowed bool) {
		t.Helper()
		writes, signs := x.r.publicationCounts(), signer.calls
		spool := &streamedCreateSpool{path: t.TempDir()}
		got, err := nexttrust.PrepareCandidateScaleMemberStreamedCreates(ctx, st.delta(t, x.host), in, req, spool, signer, budget, ob)
		if got != nil || err == nil || signer.calls != signs || x.r.publicationCounts() != writes || (!stageAllowed && spool.puts != 0) {
			t.Fatal("invalid create returned, signed, or unexpectedly staged", err)
		}
	}
	before := scaleMemberWriterAccess(t, st, writer, writerPair)
	reject(before, ws, streamedMemberCreates(), b, oci, false)
	selected, err := nexttrust.SelectCandidateExistingDevice(ctx, st.delta(t, x.host), initial, st.prior, writer.id, b.Fixture)
	if err != nil || selected == nil {
		t.Fatal(err)
	}
	position, err := st.prior.Value()
	if err != nil {
		t.Fatal(err)
	}
	promote := &nexttrust.CandidateScaleWriterPromotionInput{Expected: position, Target: *selected}
	promotion, err := nextrepo.PrepareCandidateScaleWriterPromotion(ctx, st.delta(t, x.host), initial, st.prior, promote, x.f.device.signer, x.f.budget)
	if err != nil || promotion == nil {
		t.Fatal(err)
	}
	delta, retained := ordinaryPlanReader(t, st, promotion, len(promotion.Bundles))
	auth, err := nexttrust.VerifyCandidatePublishedScaleWriterPromotion(ctx, delta, initial, st.prior, promote, &promotion.Cut, b.Fixture)
	if err != nil || auth == nil {
		t.Fatal(err)
	}
	st.prior = auth
	st.appendCut(t, promotion, retained)
	in := scaleMemberWriterAccess(t, st, writer, writerPair)
	wrong := *in
	wrong.Witness = before.Witness
	reject(&wrong, ws, streamedMemberCreates(), b, oci, false)
	wrong = *in
	wrong.Expected.Workspace[0] ^= 1
	reject(&wrong, ws, streamedMemberCreates(), b, oci, false)
	wrong = *in
	wrong.Identity = readerPair.Identity
	reject(&wrong, ws, streamedMemberCreates(), b, oci, false)
	reject(in, rs, streamedMemberCreates(), b, oci, false)
	reject(scaleMemberWriterAccess(t, st, reader, readerPair), rs, streamedMemberCreates(), b, oci, false)
	wrong = *in
	wrong.Selected = []nexttrust.CandidateFixtureLocator{x.f.creation.Locator, x.f.creation.Locator}
	reject(&wrong, ws, streamedMemberCreates(), b, oci, false)
	small := b
	small.MaxMaterialBytes = 1
	reject(in, ws, streamedMemberCreates(), small, oci, false)
	invalid := streamedMemberCreates()
	invalid[1].Metadata.Merge = nextwire.MergeDotenv
	reject(in, ws, invalid, b, oci, false)
	short := streamedMemberCreates()
	short[1].Reader = bytes.NewReader([]byte{1})
	reject(in, ws, short, b, oci, true)
	lowOCI := oci
	lowOCI.MaxManifestBytes = 64
	reject(in, ws, streamedMemberCreates(), b, lowOCI, true)
	// Corrupted current selected control root must fail before local staging.
	cmp := routeComparison{s: st}
	anchorPath := historicalFixtureManifestPath(t, st.bindings, promotion.Cut.Anchor)
	cmp.withDamagedRetainedObject(t, anchorPath, false, func() { reject(in, ws, streamedMemberCreates(), b, oci, false) })
	// A correctly produced signature is not enough if local staging
	// changed after the pre-sign independent readback. No result escapes.
	postSignSpool := &streamedCreateSpool{path: t.TempDir()}
	hook := &streamedCreateHookSigner{Signer: writer.signer, after: func() error {
		return os.Remove(postSignSpool.file(postSignSpool.objects[len(postSignSpool.objects)-1]))
	}}
	beforeWrites := x.r.publicationCounts()
	if got, e := nexttrust.PrepareCandidateScaleMemberStreamedCreates(ctx, st.delta(t, x.host), in, streamedMemberCreates(), postSignSpool, hook, b, oci); got != nil || e == nil || hook.calls != 1 || x.r.publicationCounts() != beforeWrites {
		t.Fatal("post-sign missing material returned plan", e)
	}
	pinBefore, err := st.store.Read(ctx)
	if err != nil || pinBefore == nil {
		t.Fatal(err)
	}
	spool := &streamedCreateSpool{path: t.TempDir()}
	writes, signs := x.r.publicationCounts(), ws.calls
	getM, getB, _ := x.r.counts()
	out, err := nexttrust.PrepareCandidateScaleMemberStreamedCreates(ctx, st.delta(t, x.host), in, streamedMemberCreates(), spool, ws, b, oci)
	if err != nil || out == nil || ws.calls != signs+1 || x.r.publicationCounts() != writes || spool.puts != 3 || spool.reads != 9 {
		t.Fatal("actual streamed own member prepare", err)
	}
	pinAfter, err := st.store.Read(ctx)
	if err != nil || pinAfter == nil || *pinAfter != *pinBefore {
		t.Fatal("authority pin mutated")
	}
	assertStreamedPreparedLegacy(t, out, spool, b, oci)
	m1, b1, _ := x.r.counts()
	t.Logf("actual member streamed prepared two edits, local spool PUT%d read%d, prior verified GET%d/%d, one own signature, zero publication writes", spool.puts, spool.reads, m1-getM, b1-getB)
}

func assertStreamedPreparedLegacy(t *testing.T, out *nexttrust.CandidatePreparedStreamedCreates, spool *streamedCreateSpool, b nexttrust.CandidateCreationBudget, oci nexttrust.CandidateOCIBudget) {
	t.Helper()
	record, changes, err := out.Records()
	if err != nil {
		t.Fatal(err)
	}
	versions, err := out.Versions()
	if err != nil || len(versions) != 2 || versions[0] == versions[1] {
		t.Fatal(err)
	}
	binding, manifest, err := out.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	rec, err := nextwire.DecodeCommit(record, b.Fixture.MaxRecordBytes)
	if err != nil || rec.Ref != binding.Locator.Owner || rec.Commit.Changes != nextwire.ObjectID(sha256.Sum256(changes)) || versions[0].Commit != rec.Ref.Statement || versions[1].Commit != rec.Ref.Statement {
		t.Fatal("exact record/changes/versions", err)
	}
	objects := [][]byte{record, changes}
	for _, id := range spool.objects {
		raw, err := os.ReadFile(spool.file(id))
		if err != nil {
			t.Fatal(err)
		}
		if nextwire.ObjectID(sha256.Sum256(raw)) != id {
			t.Fatal("spool identity")
		}
		objects = append(objects, raw)
	}
	bundle := nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureCommitRoot, Owner: rec.Ref, Objects: objects}
	_, locs, err := nexttrust.BuildCandidateFixtureReader([]nexttrust.CandidateFixtureBundle{bundle}, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: b.MaxChunks + 2, MaxBytes: b.MaxPlanBytes})
	if err != nil || len(locs) != 1 || locs[0] != binding.Locator {
		t.Fatal("legacy locator", err)
	}
	legacy, err := nexttrust.EncodeCandidateOCIFixtureRoot(&bundle, &locs[0], oci)
	if err != nil || legacy.Binding != binding || !bytes.Equal(legacy.ManifestBytes, manifest) {
		t.Fatal("exact old physical output", err)
	}
	var m ocispec.Manifest
	if err = json.Unmarshal(manifest, &m); err != nil || len(m.Layers) != 5 {
		t.Fatal("actual ordered root layers", err)
	}
	record[0] ^= 1
	manifest[0] ^= 1
	versions[0].Artifact[0] ^= 1
	again, _, err := out.Records()
	if err != nil || bytes.Equal(again, record) {
		t.Fatal("caller mutation")
	}
	_, againManifest, err := out.Manifest()
	if err != nil || bytes.Equal(againManifest, manifest) {
		t.Fatal("manifest mutation")
	}
	againVersions, err := out.Versions()
	if err != nil || againVersions[0] == versions[0] {
		t.Fatal("versions mutation")
	}
}
