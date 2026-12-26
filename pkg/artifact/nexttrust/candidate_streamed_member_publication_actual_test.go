//go:build fixture

package nexttrust_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
)

type rootedStreamPublicationStage struct {
	dir      string
	wire     []byte
	shape    *nexttrust.CandidateStreamedPublicationShape
	versions []nextwire.VersionID
}

func prepareRootedStreamPublication(t *testing.T, st *publicPositionalSeries, in *nexttrust.CandidateScaleMemberWriterInput, edits []nexttrust.CandidateStreamedMemberEdit, signer *memberWriterCountingSigner, b nexttrust.CandidateCreationBudget) *rootedStreamPublicationStage {
	t.Helper()
	out := &rootedStreamPublicationStage{dir: t.TempDir()}
	store, err := nextmemberlocal.OpenStreamStore(out.dir, streamedStoreBudget())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	err = store.Run(t.Context(), func(stage *nextmemberlocal.StreamSession) error {
		p, e := nexttrust.PrepareCandidateScaleMemberStreamedEdits(t.Context(), st.delta(t, st.x.host), in, edits, stage, signer, b, st.budget.Roots)
		if e != nil {
			return e
		}
		signed, e := nexttrust.SignCandidateStreamedIntent(t.Context(), st.delta(t, st.x.host), in, p, stage, signer, b, st.budget.Roots, 1<<20)
		if e != nil {
			return e
		}
		out.wire, e = signed.Wire()
		if e != nil {
			return e
		}
		out.shape, e = signed.PublicationShape()
		if e != nil {
			return e
		}
		out.versions, e = p.Versions()
		if e != nil {
			return e
		}
		// Independent old exact buffered shape is a test oracle only.
		objects := [][]byte{out.shape.Prefix[1].Bytes, out.shape.Prefix[2].Bytes}
		for _, m := range out.shape.Materials {
			raw, e := stage.ReadMaterial(t.Context(), m.Object, int(m.Descriptor.Size))
			if e != nil {
				return e
			}
			objects = append(objects, raw)
		}
		bundle := nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureCommitRoot, Owner: out.shape.Binding.Locator.Owner, Objects: objects}
		_, locs, e := nexttrust.BuildCandidateFixtureReader([]nexttrust.CandidateFixtureBundle{bundle}, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: b.MaxChunks + 2, MaxBytes: b.MaxPlanBytes})
		if e != nil || len(locs) != 1 || locs[0] != out.shape.Binding.Locator {
			t.Fatal("legacy exact locator", e)
		}
		root, e := nexttrust.EncodeCandidateOCIFixtureRoot(&bundle, &locs[0], st.budget.Roots)
		if e != nil || root.Binding != out.shape.Binding || !bytes.Equal(root.ManifestBytes, out.shape.ManifestBytes) {
			t.Fatal("legacy exact manifest", e)
		}
		// Detached shape cannot change signed proof. The real verified
		// stage must independently recover exact bytes (not this object).
		detached, e := signed.PublicationShape()
		if e != nil {
			return e
		}
		detached.ManifestBytes[0] ^= 1
		detached.Prefix[1].Bytes[0] ^= 1
		e = stage.StageIntent(t.Context(), signed)
		if e != nil {
			return e
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func runRootedStreamPublication(t *testing.T, st *publicPositionalSeries, stage *rootedStreamPublicationStage, in *nexttrust.CandidateScaleMemberWriterInput, bindings []nexttrust.CandidateOCIRootBinding, b nexttrust.CandidateCreationBudget, pubBudget nextfixtureoci.LocalFixturePublicationBudget) (*nextfixtureoci.LocalMemberPublicationResult, error) {
	t.Helper()
	// Fresh independent HTTP publisher and freshly opened rooted stage,
	// no signer, caller-selected override, or prior operation cache.
	pub, e := nextfixtureoci.NewLocalScaleMemberPublisher(st.x.host, testControlRepo, testDataRepo, pubBudget)
	if e != nil {
		t.Fatal(e)
	}
	store, e := nextmemberlocal.OpenStreamStore(stage.dir, streamedStoreBudget())
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = store.Close() }()
	var out *nextfixtureoci.LocalMemberPublicationResult
	e = store.Run(t.Context(), func(s *nextmemberlocal.StreamSession) error {
		var err error
		out, err = pub.PublishStreamed(t.Context(), in, s, bindings, st.routes, st.routeCount(), b, 1<<20)
		raw, re := s.ReadIntent(t.Context())
		if re != nil || !bytes.Equal(raw, stage.wire) {
			t.Fatal("exact pending lost", re)
		}
		return err
	})
	return out, e
}

// Simulate only a later response mutation by the untrusted stage read
// capability, after actual fresh preflight. No disk mutation or new signer.
type laterStreamStageDamage struct {
	*nextmemberlocal.StreamSession
	calls, damageAt int
}

func (s *laterStreamStageDamage) ReadMaterial(ctx context.Context, id nextwire.ObjectID, limit int) ([]byte, error) {
	raw, e := s.StreamSession.ReadMaterial(ctx, id, limit)
	s.calls++
	if e == nil && s.calls == s.damageAt && len(raw) > 0 {
		raw[len(raw)-1] ^= 1
	}
	return raw, e
}
func rejectLaterStreamDamage(t *testing.T, st *publicPositionalSeries, stage *rootedStreamPublicationStage, in *nexttrust.CandidateScaleMemberWriterInput, b nexttrust.CandidateCreationBudget) {
	t.Helper()
	pub, e := nextfixtureoci.NewLocalScaleMemberPublisher(st.x.host, testControlRepo, testDataRepo, *st.budget)
	if e != nil {
		t.Fatal(e)
	}
	store, e := nextmemberlocal.OpenStreamStore(stage.dir, streamedStoreBudget())
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = store.Close() }()
	before := st.x.r.publicationCounts()
	e = store.Run(t.Context(), func(session *nextmemberlocal.StreamSession) error {
		damage := &laterStreamStageDamage{StreamSession: session, damageAt: len(stage.shape.Materials) + 1}
		out, e := pub.PublishStreamed(t.Context(), in, damage, st.bindings, st.routes, st.routeCount(), b, 1<<20)
		if out == nil || out.State != nextfixtureoci.LocalMemberPublicationUnknown || !errors.Is(e, nextfixtureoci.ErrLocalMemberPublicationUnknown) || damage.calls != damage.damageAt {
			t.Fatal("later corrupt Pack accepted", out, e, damage.calls)
		}
		wire, e := session.ReadIntent(t.Context())
		if e != nil || !bytes.Equal(wire, stage.wire) {
			t.Fatal("pending lost", e)
		}
		return nil
	})
	after := st.x.r.publicationCounts()
	if e != nil || after.manifestPuts != before.manifestPuts || after.accepted != before.accepted {
		t.Fatal("later corrupt Pack produced root", e)
	}
	for _, m := range stage.shape.Materials {
		path := fmt.Sprintf("/v2/%s/blobs/%s", testDataRepo, m.Descriptor.Digest)
		if st.x.r.blobUploadCount(path) != 0 {
			t.Fatal("unverified later Pack uploaded")
		}
	}
}

type aliasedStreamStageIntent struct {
	*nextmemberlocal.StreamSession
	raw     []byte
	mutated bool
}

func (s *aliasedStreamStageIntent) ReadIntent(ctx context.Context) ([]byte, error) {
	if s.raw != nil {
		return s.raw, nil
	}
	raw, e := s.StreamSession.ReadIntent(ctx)
	if e == nil {
		s.raw = raw
	}
	return raw, e
}
func (s *aliasedStreamStageIntent) ReadMaterial(ctx context.Context, id nextwire.ObjectID, limit int) ([]byte, error) {
	raw, e := s.StreamSession.ReadMaterial(ctx, id, limit)
	if e == nil && !s.mutated && len(s.raw) > 0 {
		s.raw[len(s.raw)-1] ^= 1
		s.mutated = true
	}
	return raw, e
}
func rejectAliasedStreamIntent(t *testing.T, st *publicPositionalSeries, stage *rootedStreamPublicationStage, in *nexttrust.CandidateScaleMemberWriterInput, b nexttrust.CandidateCreationBudget) {
	t.Helper()
	pub, e := nextfixtureoci.NewLocalScaleMemberPublisher(st.x.host, testControlRepo, testDataRepo, *st.budget)
	if e != nil {
		t.Fatal(e)
	}
	store, e := nextmemberlocal.OpenStreamStore(stage.dir, streamedStoreBudget())
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = store.Close() }()
	before := st.x.r.publicationCounts()
	e = store.Run(t.Context(), func(session *nextmemberlocal.StreamSession) error {
		alias := &aliasedStreamStageIntent{StreamSession: session}
		out, e := pub.PublishStreamed(t.Context(), in, alias, st.bindings, st.routes, st.routeCount(), b, 1<<20)
		if out != nil || !errors.Is(e, nexttrust.ErrReference) || !alias.mutated {
			t.Fatal("stage aliased intent mutation accepted", out, e)
		}
		wire, e := session.ReadIntent(t.Context())
		if e != nil || !bytes.Equal(wire, stage.wire) {
			t.Fatal("actual pending changed", e)
		}
		return nil
	})
	if e != nil || st.x.r.publicationCounts() != before {
		t.Fatal("aliased stage wrote", e)
	}
}

func TestCandidateStreamedMemberPublicationActualExactRetry(t *testing.T) {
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
	x.f.budget.Fixture.Material.MaxRequests = 8
	x.f.budget.Fixture.Material.MaxChunks = 8
	x.f.budget.Fixture.Material.MaxFetchedBytes = 16 << 20
	b := nexttrust.CandidateCreationBudget(x.f.budget)
	selected, e := nexttrust.SelectCandidateExistingDevice(ctx, st.delta(t, x.host), initial, st.prior, writer.id, b.Fixture)
	if e != nil || selected == nil {
		t.Fatal(e)
	}
	pos, e := st.prior.Value()
	if e != nil {
		t.Fatal(e)
	}
	promote := &nexttrust.CandidateScaleWriterPromotionInput{Expected: pos, Target: *selected}
	promotion, e := nextrepo.PrepareCandidateScaleWriterPromotion(ctx, st.delta(t, x.host), initial, st.prior, promote, x.f.device.signer, x.f.budget)
	if e != nil || promotion == nil {
		t.Fatal(e)
	}
	delta, retained := ordinaryPlanReader(t, st, promotion, len(promotion.Bundles))
	auth, e := nexttrust.VerifyCandidatePublishedScaleWriterPromotion(ctx, delta, initial, st.prior, promote, &promotion.Cut, b.Fixture)
	if e != nil || auth == nil {
		t.Fatal(e)
	}
	st.prior = auth
	st.appendCut(t, promotion, retained)
	ws := &memberWriterCountingSigner{Signer: writer.signer}
	in := scaleMemberWriterAccess(t, st, writer, writerPair)
	oldA, oldB := bytes.Repeat([]byte{0x11}, 8193), bytes.Repeat([]byte{0x22}, 4099)
	in.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("old synthetic A", oldA, true), memberWriterCreate("old synthetic B", oldB, true)}
	first, e := nextrepo.PrepareCandidateScaleMemberCommit(ctx, st.delta(t, x.host), in, ws, b)
	if e != nil || first == nil || len(first.Versions) != 2 {
		t.Fatal(e)
	}
	ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{first.Bundle}, []nexttrust.CandidateFixtureLocator{first.Locator})
	in.Edits = nil
	in.Selected = []nexttrust.CandidateFixtureLocator{first.Locator}
	mixed := streamedMemberMixedEdits(first.Versions[0], first.Versions[1])
	b.Fixture.Material.MaxRequests = 4
	b.Fixture.Material.MaxChunks = 5
	b.Fixture.Material.MaxFetchedBytes = uint64(len(oldA)+len(oldB)) + mixed[0].Value.Size + mixed[2].Value.Size
	stage := prepareRootedStreamPublication(t, st, in, mixed, ws, b)
	if len(stage.shape.Materials) != 3 || len(stage.versions) != 3 || ws.calls != 3 {
		t.Fatal("actual mixed preparation")
	}
	pinBefore, e := st.store.Read(ctx)
	if e != nil || pinBefore == nil {
		t.Fatal(e)
	}
	fresh := scaleMemberWriterAccess(t, st, writer, writerPair)
	baseline := x.r.publicationCounts()
	reject := func(access *nexttrust.CandidateScaleMemberWriterInput, bindings []nexttrust.CandidateOCIRootBinding, budget nextfixtureoci.LocalFixturePublicationBudget, want error) {
		t.Helper()
		out, e := runRootedStreamPublication(t, st, stage, access, bindings, b, budget)
		if out != nil || e == nil || want != nil && !errors.Is(e, want) || baseline != x.r.publicationCounts() || ws.calls != 3 {
			t.Fatal("invalid preflight wrote", out, e)
		}
	}
	bad := *fresh
	bad.Expected.Anchor = initial.Anchor.Owner
	reject(&bad, st.bindings, *st.budget, nexttrust.ErrCandidatePinIdentity)
	bad = *fresh
	bad.Identity = readerPair.Identity
	reject(&bad, st.bindings, *st.budget, artifact.ErrAuthority)
	bad = *fresh
	bad.Device = reader.id
	reject(&bad, st.bindings, *st.budget, nexttrust.ErrCandidatePinIdentity)
	bad = *fresh
	bad.Selected = []nexttrust.CandidateFixtureLocator{first.Locator}
	reject(&bad, st.bindings, *st.budget, artifact.ErrInvalid)
	reject(fresh, append(slices.Clone(st.bindings), stage.shape.Binding), *st.budget, nexttrust.ErrReference)
	tiny := *st.budget
	tiny.MaxPublishedBytes = 1
	reject(fresh, st.bindings, tiny, nextwire.ErrPayloadBudget)
	tiny = *st.budget
	tiny.MaxBlobBytes = 1024
	reject(fresh, st.bindings, tiny, nextwire.ErrPayloadBudget)

	// Missing local required Pack refuses before HEAD/POST/PUT.
	m := stage.shape.Materials[0]
	path := filepath.Join(stage.dir, "next-candidate-stream-pack-"+hex.EncodeToString(m.Object[:]))
	exact, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	reject(fresh, st.bindings, *st.budget, nil)
	if e = os.WriteFile(path, exact, 0o600); e != nil {
		t.Fatal(e)
	}
	// Damaged exact retained local Pack also refuses before writes.
	damaged := bytes.Clone(exact)
	damaged[len(damaged)-1] ^= 1
	if e = os.WriteFile(path, damaged, 0o600); e != nil {
		t.Fatal(e)
	}
	reject(fresh, st.bindings, *st.budget, nil)
	if e = os.WriteFile(path, exact, 0o600); e != nil {
		t.Fatal(e)
	}

	write := func(stage *rootedStreamPublicationStage) (*nextfixtureoci.LocalMemberPublicationResult, error) {
		return runRootedStreamPublication(t, st, stage, fresh, st.bindings, b, *st.budget)
	}
	assertState := func(out *nextfixtureoci.LocalMemberPublicationResult, e error, s nextfixtureoci.LocalMemberPublicationState, stage *rootedStreamPublicationStage) {
		t.Helper()
		if out == nil || out.State != s || out.Locator != stage.shape.Binding.Locator || s == nextfixtureoci.LocalMemberPublicationUnknown && !errors.Is(e, nextfixtureoci.ErrLocalMemberPublicationUnknown) || s != nextfixtureoci.LocalMemberPublicationUnknown && e != nil {
			t.Fatal(out, e)
		}
	}
	rejectAliasedStreamIntent(t, st, stage, fresh, b)
	rejectLaterStreamDamage(t, st, stage, fresh, b)
	if ws.calls != 3 {
		t.Fatal("later damage signer")
	}
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	out, e := write(stage)
	assertState(out, e, nextfixtureoci.LocalMemberPublicationUnknown, stage)
	partial := x.r.publicationCounts()
	m0, b0, _ := x.r.counts()
	out, e = write(stage)
	assertState(out, e, nextfixtureoci.LocalMemberPublished, stage)
	m1, b1, _ := x.r.counts()
	complete := x.r.publicationCounts()
	if complete.accepted-partial.accepted != 1 || ws.calls != 3 {
		t.Fatal("exact retry")
	}
	t.Logf("mixed streamed partial retry GET%d/%d HEAD%d POST%d blobPUT%d manifestPUT%d, material3", m1-m0, b1-b0, complete.heads-partial.heads, complete.posts-partial.posts, complete.blobPuts-partial.blobPuts, complete.manifestPuts-partial.manifestPuts)
	m0, b0, _ = x.r.counts()
	out, e = write(stage)
	assertState(out, e, nextfixtureoci.LocalMemberAlreadyPublished, stage)
	m1, b1, _ = x.r.counts()
	if x.r.publicationCounts() != complete || ws.calls != 3 {
		t.Fatal("exact existing rewrite")
	}
	t.Logf("mixed streamed existing GET%d/%d, zero HEAD/POST/PUT and signer", m1-m0, b1-b0)

	// Actual already-present root must not use local Packs as fallback
	// or issue repair writes after missing/corrupt remote material/config/
	// record/Changes/manifest bytes.
	cmp := routeComparison{s: st}
	remotePaths := []string{
		fmt.Sprintf("/v2/%s/blobs/%s", testDataRepo, m.Descriptor.Digest),
		fmt.Sprintf("/v2/%s/blobs/%s", testDataRepo, stage.shape.Prefix[0].Descriptor.Digest),
		fmt.Sprintf("/v2/%s/blobs/%s", testDataRepo, stage.shape.Prefix[1].Descriptor.Digest),
		fmt.Sprintf("/v2/%s/blobs/%s", testDataRepo, stage.shape.Prefix[2].Descriptor.Digest),
	}
	// Config may also be used by prior fixture roots, but prior reader
	// doesn't read the OCI config: this exact readback checks it.
	for _, path := range remotePaths {
		for _, corrupt := range []bool{false, true} {
			cmp.withDamagedRetainedObject(t, path, corrupt, func() {
				out, e := write(stage)
				assertState(out, e, nextfixtureoci.LocalMemberPublicationUnknown, stage)
				if x.r.publicationCounts() != complete || ws.calls != 3 {
					t.Fatal("missing/corrupt exact root repair or signer")
				}
			})
		}
	}

	// A malformed physically present manifest is Unknown, never
	// absence. In contrast only exact 404 permits publishing the same
	// signed immutable root; no trusted historical presence is stored.
	manifestPath := fmt.Sprintf("/v2/%s/manifests/%s", testDataRepo, digest.FromBytes(stage.shape.ManifestBytes))
	cmp.withDamagedRetainedObject(t, manifestPath, true, func() {
		out, e := write(stage)
		assertState(out, e, nextfixtureoci.LocalMemberPublicationUnknown, stage)
		if x.r.publicationCounts() != complete || ws.calls != 3 {
			t.Fatal("corrupt manifest rewritten")
		}
	})
	cmp.withDamagedRetainedObject(t, manifestPath, false, func() {
		out, e := write(stage)
		assertState(out, e, nextfixtureoci.LocalMemberPublished, stage)
		after := x.r.publicationCounts()
		if after.manifestPuts-complete.manifestPuts != 1 || after.posts != complete.posts || after.blobPuts != complete.blobPuts || ws.calls != 3 {
			t.Fatal("explicit absent exact root retry not bounded", after, complete)
		}
		complete = after
	})

	// Separate second actual signed immutable stage: server accepted
	// manifest but replies error, new publisher/lock retries exact
	// readback without a new signer, HEAD or write.
	st.bindings = append(st.bindings, stage.shape.Binding)
	in = scaleMemberWriterAccess(t, st, writer, writerPair)
	in.Selected = []nexttrust.CandidateFixtureLocator{first.Locator, stage.shape.Binding.Locator}
	b.Fixture.Material.MaxRequests = 8
	b.Fixture.Material.MaxChunks = 8
	b.Fixture.Material.MaxFetchedBytes = 16 << 20
	second := prepareRootedStreamPublication(t, st, in, []nexttrust.CandidateStreamedMemberEdit{{Kind: nexttrust.CandidateMemberCreate, Value: &nexttrust.CandidateStreamedMemberCreate{Metadata: nextwire.Metadata{Name: "second synthetic", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Size: 3, Reader: bytes.NewReader([]byte{1, 2, 3})}}}, ws, b)
	fresh = scaleMemberWriterAccess(t, st, writer, writerPair)
	before := x.r.publicationCounts()
	x.r.mu.Lock()
	x.r.errorAfterManifestAccepted = true
	x.r.mu.Unlock()
	out, e = write(second)
	x.r.mu.Lock()
	x.r.errorAfterManifestAccepted = false
	x.r.mu.Unlock()
	assertState(out, e, nextfixtureoci.LocalMemberPublicationUnknown, second)
	accepted := x.r.publicationCounts()
	if accepted.accepted <= before.accepted || ws.calls != 5 {
		t.Fatal("second exact root not accepted before error")
	}
	m0, b0, _ = x.r.counts()
	out, e = write(second)
	assertState(out, e, nextfixtureoci.LocalMemberAlreadyPublished, second)
	m1, b1, _ = x.r.counts()
	if x.r.publicationCounts() != accepted || ws.calls != 5 {
		t.Fatal("post-accept exact retry rewrote or signed")
	}
	t.Logf("post-accept error fresh streamed retry GET%d/%d, zero writes/signer", m1-m0, b1-b0)
	pinAfter, e := st.store.Read(ctx)
	if e != nil || pinAfter == nil || pinAfter.Value != pinBefore.Value || pinAfter.LocalGeneration != pinBefore.LocalGeneration {
		t.Fatal("authority pin moved", e)
	}
}

// Explicit publication-stage boundary shape, not a signer or writer.
var _ nextfixtureoci.StreamedMemberPublicationStage = (*nextmemberlocal.StreamSession)(nil)
