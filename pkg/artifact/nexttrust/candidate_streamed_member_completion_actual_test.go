//go:build fixture

package nexttrust_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberflow"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// Prospective remote reads counted independently of prior proof reads.
// Optional untrusted callback can mutate caller-owned input to prove the
// signed observation uses its own exact snapshot before any I/O.
type completionCountedTransport struct {
	base             nexttrust.CandidateOCITransport
	manifests, blobs atomic.Int64
	once             sync.Once
	hook             func()
}

func (s *completionCountedTransport) CandidateConcurrentReadSafe() {}
func (s *completionCountedTransport) observe() {
	s.once.Do(func() {
		if s.hook != nil {
			s.hook()
		}
	})
}
func (s *completionCountedTransport) ReadManifest(ctx context.Context, p nexttrust.CandidateFixturePlacement, id nexttrust.CandidateOCIManifestID, limit int) (ocispec.Descriptor, []byte, error) {
	s.manifests.Add(1)
	s.observe()
	return s.base.ReadManifest(ctx, p, id, limit)
}
func (s *completionCountedTransport) ReadBlob(ctx context.Context, p nexttrust.CandidateFixturePlacement, d *ocispec.Descriptor, limit int) ([]byte, error) {
	s.blobs.Add(1)
	s.observe()
	return s.base.ReadBlob(ctx, p, d, limit)
}

func completionRemote(t *testing.T, st *publicPositionalSeries) *completionCountedTransport {
	t.Helper()
	base, e := nextfixtureoci.NewLocalReadTransport(st.x.host, testControlRepo, testDataRepo)
	if e != nil {
		t.Fatal(e)
	}
	return &completionCountedTransport{base: base}
}
func completionPrior(t *testing.T, st *publicPositionalSeries, transport nexttrust.CandidateOCITransport) *nexttrust.CandidateDeltaFixtureReader {
	t.Helper()
	r, e := nexttrust.NewCandidateFixtureOCIReader(transport, st.bindings, st.budget.Roots)
	if e != nil {
		t.Fatal(e)
	}
	out, e := nexttrust.NewCandidateDeltaFixtureReader(r, st.routes, st.routeCount())
	if e != nil {
		t.Fatal(e)
	}
	return out
}

type actualCompletionInput struct {
	wire      []byte
	binding   nexttrust.CandidateOCIRootBinding
	materials []nexttrust.CandidateStreamedMaterialDescriptor
	versions  []nextwire.VersionID
	shape     *nexttrust.CandidateStreamedPublicationShape
}

func readActualServiceIntent(t *testing.T, st *publicPositionalSeries, store *nextmemberlocal.StreamStore, in *nexttrust.CandidateScaleMemberWriterInput, b nexttrust.CandidateCreationBudget) *actualCompletionInput {
	t.Helper()
	out := &actualCompletionInput{}
	e := store.Run(t.Context(), func(session *nextmemberlocal.StreamSession) error {
		wire, e := session.ReadIntent(t.Context())
		if e != nil {
			return e
		}
		out.wire = wire
		p, e := nexttrust.RecoverCandidateStreamedIntent(t.Context(), st.delta(t, st.x.host), in, wire, session, b, st.budget.Roots, 1<<20)
		if e != nil {
			return e
		}
		out.materials, e = p.MaterialDescriptors()
		if e != nil {
			return e
		}
		out.shape, e = p.PublicationShape()
		if e != nil {
			return e
		}
		out.binding = out.shape.Binding
		reopened, e := p.Reopened()
		if e != nil {
			return e
		}
		out.versions, e = reopened.Versions()
		return e
	})
	if e != nil {
		t.Fatal(e)
	}
	return out
}

func assertRemoteCompletion(t *testing.T, p *nexttrust.VerifiedCandidateStreamedCompletion, e error, expected *actualCompletionInput) {
	t.Helper()
	if p == nil || e != nil || !p.MatchesIntent(expected.wire) {
		t.Fatal("remote completion", e)
	}
	binding, e := p.Binding()
	if e != nil || binding != expected.binding {
		t.Fatal("exact physical root", e)
	}
	desc, e := p.MaterialDescriptors()
	if e != nil || !slices.Equal(desc, expected.materials) {
		t.Fatal("exact required material", e)
	}
	// Detached views cannot alter the opaque completion.
	if len(desc) > 0 {
		desc[0].Object[0] ^= 1
		desc[0].WireBytes++
		again, e := p.MaterialDescriptors()
		if e != nil || !slices.Equal(again, expected.materials) {
			t.Fatal("mutable completion descriptor", e)
		}
	}
}

func checkCompletionRemoteDamage(t *testing.T, st *publicPositionalSeries, expected *actualCompletionInput, in *nexttrust.CandidateScaleMemberWriterInput, b nexttrust.CandidateCreationBudget) {
	t.Helper()
	writes := st.x.r.publicationCounts()
	paths := []string{
		fmt.Sprintf("/v2/%s/manifests/%s", testDataRepo, digest.FromBytes(expected.shape.ManifestBytes)),
	}
	for _, blob := range expected.shape.Prefix {
		paths = append(paths, fmt.Sprintf("/v2/%s/blobs/%s", testDataRepo, blob.Descriptor.Digest))
	}
	for _, m := range expected.shape.Materials {
		paths = append(paths, fmt.Sprintf("/v2/%s/blobs/%s", testDataRepo, m.Descriptor.Digest))
	}
	cmp := routeComparison{s: st}
	for _, path := range paths {
		for _, corrupt := range []bool{false, true} {
			cmp.withDamagedRetainedObject(t, path, corrupt, func() {
				p, e := nexttrust.RecoverPublishedCandidateStreamedCompletion(t.Context(), completionRemote(t, st), st.delta(t, st.x.host), in, expected.wire, b, st.budget.Roots, 1<<20)
				if p != nil || e == nil || st.x.r.publicationCounts() != writes {
					t.Fatal("damaged remote completion accepted/wrote", path, corrupt, e)
				}
			})
		}
	}
}

func TestCandidateStreamedRemoteOnlyCompletionActual(t *testing.T) {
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
	stale := scaleMemberWriterAccess(t, st, writer, writerPair)
	selected, e := nexttrust.SelectCandidateExistingDevice(ctx, st.delta(t, x.host), initial, st.prior, writer.id, b.Fixture)
	if e != nil || selected == nil {
		t.Fatal(e)
	}
	promote := &nexttrust.CandidateScaleWriterPromotionInput{Expected: stale.Expected, Target: *selected}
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
	access := func() *nexttrust.CandidateScaleMemberWriterInput {
		return scaleMemberWriterAccess(t, st, writer, writerPair)
	}
	in := access()
	in.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("completion old A", bytes.Repeat([]byte{0x11}, 8193), true), memberWriterCreate("completion old B", bytes.Repeat([]byte{0x22}, 4099), true)}
	first, e := nextrepo.PrepareCandidateScaleMemberCommit(ctx, st.delta(t, x.host), in, writer.signer, b)
	if e != nil || first == nil || len(first.Versions) != 2 {
		t.Fatal(e)
	}
	ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{first.Bundle}, []nexttrust.CandidateFixtureLocator{first.Locator})
	pinBefore, e := st.store.Read(ctx)
	if e != nil || pinBefore == nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	svc, store := openActualStreamService(t, st, dir, b, streamedStoreBudget())
	ws := &memberWriterCountingSigner{Signer: writer.signer}
	out, e := svc.Begin(ctx, &nextmemberflow.StreamBeginRequest{Scope: streamServiceContext(st, access()), Selected: []nexttrust.CandidateFixtureLocator{first.Locator}, Edits: streamedMemberMixedEdits(first.Versions[0], first.Versions[1])}, ws)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamPublishedPendingRetained, false)
	expected := readActualServiceIntent(t, st, store, access(), b)
	if len(expected.materials) != 3 || len(expected.versions) != 3 || out.Locator != expected.binding.Locator || ws.calls != 2 {
		t.Fatal("actual published service")
	}
	_ = store.Close()
	writes := x.r.publicationCounts()

	// No local store or Pack capability supplied at all. Entire
	// prospective root comes from independent actual loopback reads.
	remote := completionRemote(t, st)
	m0, b0, _ := x.r.counts()
	proof, e := nexttrust.RecoverPublishedCandidateStreamedCompletion(ctx, remote, st.delta(t, x.host), access(), expected.wire, b, st.budget.Roots, 1<<20)
	m1, b1, _ := x.r.counts()
	assertRemoteCompletion(t, proof, e, expected)
	if remote.manifests.Load() != 1 || remote.blobs.Load() != 6 || x.r.publicationCounts() != writes || ws.calls != 2 {
		t.Fatal("prospective remote read count/writes", remote.manifests.Load(), remote.blobs.Load())
	}
	t.Logf("actual remote-only mixed completion GET%d/%d total, prospective GET1/6, zero local Pack capability, signer/writes", m1-m0, b1-b0)
	zero := &nexttrust.VerifiedCandidateStreamedCompletion{}
	if zero.MatchesIntent(expected.wire) {
		t.Fatal("zero proof")
	}
	if _, e = zero.Binding(); e == nil {
		t.Fatal("zero binding")
	}
	if _, e = zero.MaterialDescriptors(); e == nil {
		t.Fatal("zero material")
	}

	rejectBeforeRemote := func(in *nexttrust.CandidateScaleMemberWriterInput, wire []byte, want error) {
		t.Helper()
		r := completionRemote(t, st)
		p, e := nexttrust.RecoverPublishedCandidateStreamedCompletion(ctx, r, st.delta(t, x.host), in, wire, b, st.budget.Roots, 1<<20)
		if p != nil || e == nil || want != nil && !errors.Is(e, want) || r.manifests.Load() != 0 || r.blobs.Load() != 0 || x.r.publicationCounts() != writes {
			t.Fatal("invalid exact intent reached prospective remote", e, r.manifests.Load(), r.blobs.Load())
		}
	}
	bad := access()
	bad.Expected.Anchor = initial.Anchor.Owner
	rejectBeforeRemote(bad, expected.wire, nexttrust.ErrCandidatePinIdentity)
	rejectBeforeRemote(stale, expected.wire, nexttrust.ErrCandidatePinIdentity)
	bad = access()
	bad.Identity = readerPair.Identity
	rejectBeforeRemote(bad, expected.wire, artifact.ErrAuthority)
	bad = access()
	bad.Device = reader.id
	rejectBeforeRemote(bad, expected.wire, nexttrust.ErrCandidatePinIdentity)
	bad = access()
	bad.Selected = []nexttrust.CandidateFixtureLocator{first.Locator}
	rejectBeforeRemote(bad, expected.wire, artifact.ErrInvalid)
	wrongWire := bytes.Clone(expected.wire)
	wrongWire[len(wrongWire)-1] ^= 1
	rejectBeforeRemote(access(), wrongWire, nil)
	rejectBeforeRemote(access(), append(bytes.Clone(expected.wire), 0), nil)

	// Actual prior selected source missing must fail before any
	// prospective remote manifest or Material request.
	cmp := routeComparison{s: st}
	path := historicalFixtureManifestPath(t, st.bindings, first.Locator)
	cmp.withDamagedRetainedObject(t, path, false, func() { rejectBeforeRemote(access(), expected.wire, nil) })
	// Verify exact input snapshot before untrusted prior transport I/O.
	// Mutating caller-owned wire or Device during read cannot change
	// the authenticated proof or create an aliased result.
	mutable := bytes.Clone(expected.wire)
	bound := access()
	priorHook := completionRemote(t, st)
	priorHook.hook = func() { mutable[len(mutable)-1] ^= 1; bound.Device = reader.id }
	prior := completionPrior(t, st, priorHook)
	r := completionRemote(t, st)
	p, e := nexttrust.RecoverPublishedCandidateStreamedCompletion(ctx, r, prior, bound, mutable, b, st.budget.Roots, 1<<20)
	assertRemoteCompletion(t, p, e, expected)
	if p.MatchesIntent(mutable) || bound.Device != reader.id || priorHook.manifests.Load() == 0 || x.r.publicationCounts() != writes {
		t.Fatal("input alias escaped")
	}

	limited := b
	limited.MaxMaterialBytes = 1
	r = completionRemote(t, st)
	p, e = nexttrust.RecoverPublishedCandidateStreamedCompletion(ctx, r, st.delta(t, x.host), access(), expected.wire, limited, st.budget.Roots, 1<<20)
	if p != nil || e == nil || x.r.publicationCounts() != writes {
		t.Fatal("insufficient aggregate material accepted")
	}
	checkCompletionRemoteDamage(t, st, expected, access(), b)

	// Another valid actual signed but not published stage is not
	// a completion of the prior operation; its exact manifest is absent.
	altIn := access()
	alt := prepareRootedStreamPublication(t, st, altIn, streamServiceCreate([]byte{1, 2, 3}, 3), ws, b)
	r = completionRemote(t, st)
	p, e = nexttrust.RecoverPublishedCandidateStreamedCompletion(ctx, r, st.delta(t, x.host), access(), alt.wire, b, st.budget.Roots, 1<<20)
	if p != nil || e == nil || r.manifests.Load() != 1 || x.r.publicationCounts() != writes || ws.calls != 4 {
		t.Fatal("unpublished valid intent accepted", e)
	}
	// Original actual pending remains exact. Completion never deletes.
	store, e = nextmemberlocal.OpenStreamStore(dir, streamedStoreBudget())
	if e != nil {
		t.Fatal(e)
	}
	streamServicePending(t, store, expected.wire)
	_ = store.Close()

	// Actual delete-only streamed signed intent: zero new Materials
	// does NOT waive manifest, config, signed prefix or old base proof.
	st.bindings = append(st.bindings, expected.binding)
	delDir := t.TempDir()
	svc, store = openActualStreamService(t, st, delDir, b, streamedStoreBudget())
	x.r.mu.Lock()
	x.r.errorAfterManifestAccepted = true
	x.r.mu.Unlock()
	out, e = svc.Begin(ctx, &nextmemberflow.StreamBeginRequest{Scope: streamServiceContext(st, access()), Selected: []nexttrust.CandidateFixtureLocator{first.Locator, expected.binding.Locator}, Edits: []nexttrust.CandidateStreamedMemberEdit{{Kind: nexttrust.CandidateMemberDelete, Artifact: expected.versions[0].Artifact, Observed: []nextwire.VersionID{expected.versions[0]}}}}, ws)
	x.r.mu.Lock()
	x.r.errorAfterManifestAccepted = false
	x.r.mu.Unlock()
	assertStreamServiceState(t, out, e, nextmemberflow.StreamPendingUnknown, true)
	deleted := readActualServiceIntent(t, st, store, access(), b)
	if len(deleted.materials) != 0 || len(deleted.versions) != 1 || out.Locator != deleted.binding.Locator || ws.calls != 6 {
		t.Fatal("actual delete-only")
	}
	_ = store.Close()
	writes = x.r.publicationCounts()
	r = completionRemote(t, st)
	m0, b0, _ = x.r.counts()
	p, e = nexttrust.RecoverPublishedCandidateStreamedCompletion(ctx, r, st.delta(t, x.host), access(), deleted.wire, b, st.budget.Roots, 1<<20)
	m1, b1, _ = x.r.counts()
	assertRemoteCompletion(t, p, e, deleted)
	if r.manifests.Load() != 1 || r.blobs.Load() != 3 || x.r.publicationCounts() != writes || ws.calls != 6 {
		t.Fatal("delete-only prospective prefix skipped", r.manifests.Load(), r.blobs.Load())
	}
	t.Logf("actual remote-only delete after accepted response error GET%d/%d total, prospective GET1/3 config/prefix, zero local Pack/signer/write", m1-m0, b1-b0)
	checkCompletionRemoteDamage(t, st, deleted, access(), b)
	store, e = nextmemberlocal.OpenStreamStore(delDir, streamedStoreBudget())
	if e != nil {
		t.Fatal(e)
	}
	streamServicePending(t, store, deleted.wire)
	_ = store.Close()

	pinAfter, e := st.store.Read(ctx)
	if e != nil || pinAfter == nil || pinAfter.Value != pinBefore.Value || pinAfter.LocalGeneration != pinBefore.LocalGeneration {
		t.Fatal("authority pin advanced", e)
	}
}
