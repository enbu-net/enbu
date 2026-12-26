//go:build fixture

package nexttrust_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberflow"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

const streamMarkerCrashMode = "ENBU_NEXT_STREAM_MARKER_TEST_CRASH"
const streamMarkerCrashDir = "ENBU_NEXT_STREAM_MARKER_TEST_DIR"
const streamMarkerCrashInput = "ENBU_NEXT_STREAM_MARKER_TEST_INPUT"
const streamMarkerName = "next-candidate-stream-member-cleanup.cbor"
const streamPendingName = "next-candidate-stream-member-intent.cbor"

// Actual process death at mechanical marker rename boundary. Parent
// supplies genuine signed intent and independently verified exact
// required Material, then freshly verifies remote after the death.
func TestCandidateStreamedMarkerCrashHelper(t *testing.T) {
	t.Parallel()
	mode := os.Getenv(streamMarkerCrashMode)
	if mode == "" {
		return
	}
	raw, e := os.ReadFile(os.Getenv(streamMarkerCrashInput))
	if e != nil {
		t.Fatal(e)
	}
	var args streamedStoreCrashArgs
	if e = artifact.DecodeBounded(raw, &args, streamedStoreCrashBytes); e != nil {
		t.Fatal(e)
	}
	store, e := nextmemberlocal.OpenStreamStore(os.Getenv(streamMarkerCrashDir), streamedStoreBudget())
	if e != nil {
		t.Fatal(e)
	}
	die := func() error { os.Exit(75); return nil }
	e = store.Run(t.Context(), func(s *nextmemberlocal.StreamSession) error {
		switch mode {
		case "before":
			return s.MarkStreamCompletionCrashFixture(t.Context(), args.Wire, args.Descs, die, nil)
		case "after":
			return s.MarkStreamCompletionCrashFixture(t.Context(), args.Wire, args.Descs, nil, die)
		default:
			t.Fatal("unknown mode")
			return nil
		}
	})
	t.Fatal("expected actual child death", e)
}

func runStreamMarkerCrash(t *testing.T, mode, dir, input string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCandidateStreamedMarkerCrashHelper$", "-test.count=1")
	cmd.Env = append(os.Environ(), streamMarkerCrashMode+"="+mode, streamMarkerCrashDir+"="+dir, streamMarkerCrashInput+"="+input)
	out, e := cmd.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(e, &exited) || exited.ExitCode() != 75 {
		t.Fatal(mode, e, string(out))
	}
}

func markerActualContext(t *testing.T, st *publicPositionalSeries, in *nexttrust.CandidateScaleMemberWriterInput, b nexttrust.CandidateCreationBudget) (*nextmemberlocal.StreamCompletionContext, *completionCountedTransport) {
	t.Helper()
	r := completionRemote(t, st)
	return &nextmemberlocal.StreamCompletionContext{Transport: r, Prior: st.delta(t, st.x.host), Access: in, Creation: b, OCI: st.budget.Roots, IntentLimit: 1 << 20}, r
}

// A valid actual different immutable root cannot stand in for the
// signed marker's exact root, even when transport gives real bytes.
type markerSwapRemote struct {
	*completionCountedTransport
	other nexttrust.CandidateOCIRootBinding
}

func (r *markerSwapRemote) ReadManifest(ctx context.Context, _ nexttrust.CandidateFixturePlacement, _ nexttrust.CandidateOCIManifestID, limit int) (ocispec.Descriptor, []byte, error) {
	return r.completionCountedTransport.ReadManifest(ctx, r.other.Locator.Placement, r.other.Manifest, limit)
}

type markerCancelRemote struct {
	*completionCountedTransport
	cancel context.CancelFunc
	after  int64
}

func (r *markerCancelRemote) ReadBlob(ctx context.Context, p nexttrust.CandidateFixturePlacement, d *ocispec.Descriptor, limit int) ([]byte, error) {
	raw, e := r.completionCountedTransport.ReadBlob(ctx, p, d, limit)
	if e == nil && r.blobs.Load() == r.after {
		r.cancel()
	}
	return raw, e
}

func readAllMarkerPacks(t *testing.T, store *nextmemberlocal.StreamStore, descs []nexttrust.CandidateStreamedMaterialDescriptor) [][]byte {
	t.Helper()
	var out [][]byte
	e := store.Run(t.Context(), func(s *nextmemberlocal.StreamSession) error {
		for _, d := range descs {
			raw, e := s.ReadMaterial(t.Context(), d.Object, int(d.WireBytes))
			if e != nil {
				return e
			}
			out = append(out, raw)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return out
}

func assertMarkerPacks(t *testing.T, store *nextmemberlocal.StreamStore, descs []nexttrust.CandidateStreamedMaterialDescriptor, expected [][]byte) {
	t.Helper()
	actual := readAllMarkerPacks(t, store, descs)
	if len(actual) != len(expected) {
		t.Fatal("Pack count changed")
	}
	for i := range actual {
		if !bytes.Equal(actual[i], expected[i]) {
			t.Fatal("Pack changed", i)
		}
	}
}

func checkActualMarkedState(t *testing.T, store *nextmemberlocal.StreamStore, wire []byte) {
	t.Helper()
	e := store.Run(t.Context(), func(s *nextmemberlocal.StreamSession) error {
		if _, e := s.ReadIntent(t.Context()); !errors.Is(e, nextmemberlocal.ErrStreamCleanupWitness) {
			t.Fatal("marker not blocking", e)
		}
		raw, e := s.ReadCleanupWitness(t.Context())
		if e != nil || !bytes.Equal(raw, wire) {
			t.Fatal("exact marker bytes", e)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
}

func checkActualMarkerDeaths(t *testing.T, st *publicPositionalSeries, in *nexttrust.CandidateScaleMemberWriterInput, expected *actualCompletionInput, packs [][]byte, b nexttrust.CandidateCreationBudget) {
	t.Helper()
	raw, e := artifact.EncodeBounded(&streamedStoreCrashArgs{Wire: expected.wire, Descs: expected.materials}, streamedStoreCrashBytes)
	if e != nil {
		t.Fatal(e)
	}
	input := filepath.Join(t.TempDir(), "marker-fixture.cbor")
	if e = os.WriteFile(input, raw, 0o600); e != nil {
		t.Fatal(e)
	}
	writes := st.x.r.publicationCounts()
	for _, mode := range []string{"before", "after"} {
		dir := t.TempDir()
		streamedStageSeed(t, dir, expected.materials, packs)
		s, e := nextmemberlocal.OpenStreamStore(dir, streamedStoreBudget())
		if e != nil {
			t.Fatal(e)
		}
		// Independently recover exact actual signed intent before creating
		// the pending fixture from genuine authenticated bytes.
		e = s.Run(t.Context(), func(session *nextmemberlocal.StreamSession) error {
			p, e := nexttrust.RecoverCandidateStreamedIntent(t.Context(), st.delta(t, st.x.host), in, expected.wire, session, b, st.budget.Roots, 1<<20)
			if e != nil {
				return e
			}
			return session.StageIntent(t.Context(), p)
		})
		_ = s.Close()
		if e != nil {
			t.Fatal(e)
		}
		original, e := os.Stat(filepath.Join(dir, streamPendingName))
		if e != nil {
			t.Fatal(e)
		}
		runStreamMarkerCrash(t, mode, dir, input)
		svc, s := openActualStreamService(t, st, dir, b, streamedStoreBudget())
		which := streamPendingName
		if mode == "after" {
			which = streamMarkerName
			checkActualMarkedState(t, s, expected.wire)
			out, e := svc.Resume(t.Context(), streamServiceContext(st, in))
			assertStreamServiceState(t, out, e, nextmemberflow.StreamReviewRequired, true)
		} else {
			streamServicePending(t, s, expected.wire)
			out, e := svc.Resume(t.Context(), streamServiceContext(st, in))
			assertStreamServiceState(t, out, e, nextmemberflow.StreamAlreadyPublishedPendingRetained, false)
		}
		after, e := os.Stat(filepath.Join(dir, which))
		if e != nil || !os.SameFile(original, after) {
			t.Fatal("atomic same-file outcome", mode, e)
		}
		assertMarkerPacks(t, s, expected.materials, packs)
		completion, reads := markerActualContext(t, st, in, b)
		e = s.Run(t.Context(), func(session *nextmemberlocal.StreamSession) error {
			return session.MarkCompletionWitness(t.Context(), completion)
		})
		if e != nil || reads.manifests.Load() != 1 {
			t.Fatal("fresh actual remote after child death", mode, e, reads.manifests.Load())
		}
		checkActualMarkedState(t, s, expected.wire)
		assertMarkerPacks(t, s, expected.materials, packs)
		_ = s.Close()
	}
	if st.x.r.publicationCounts() != writes {
		t.Fatal("marker crash retry wrote remote")
	}
}

func TestCandidateStreamedCompletionMarkerActual(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeriesMode(t, true)
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	writer, pair := scaleWriterAdmitOwnIdentity(t, st, 1, 203)
	x.f.budget.MaxChunks = 8
	x.f.budget.MaxMaterialBytes = 16 << 20
	x.f.budget.MaxPlanBytes = 20 << 20
	x.f.budget.Fixture.Material.MaxRequests = 8
	x.f.budget.Fixture.Material.MaxChunks = 8
	x.f.budget.Fixture.Material.MaxFetchedBytes = 16 << 20
	b := nexttrust.CandidateCreationBudget(x.f.budget)
	stale := scaleMemberWriterAccess(t, st, writer, pair)
	chosen, e := nexttrust.SelectCandidateExistingDevice(ctx, st.delta(t, x.host), initial, st.prior, writer.id, b.Fixture)
	if e != nil || chosen == nil {
		t.Fatal(e)
	}
	promote := &nexttrust.CandidateScaleWriterPromotionInput{Expected: stale.Expected, Target: *chosen}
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
	access := func() *nexttrust.CandidateScaleMemberWriterInput { return scaleMemberWriterAccess(t, st, writer, pair) }
	ws := &memberWriterCountingSigner{Signer: writer.signer}
	pinBefore, e := st.store.Read(ctx)
	if e != nil || pinBefore == nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	svc, store := openActualStreamService(t, st, dir, b, streamedStoreBudget())
	creates := streamedMemberCreates()
	edits := make([]nexttrust.CandidateStreamedMemberEdit, len(creates))
	for i := range creates {
		edits[i] = nexttrust.CandidateStreamedMemberEdit{Kind: nexttrust.CandidateMemberCreate, Value: &creates[i]}
	}
	out, e := svc.Begin(ctx, &nextmemberflow.StreamBeginRequest{Scope: streamServiceContext(st, access()), Edits: edits}, ws)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamPublishedPendingRetained, false)
	expected := readActualServiceIntent(t, st, store, access(), b)
	if len(expected.materials) != 3 || len(expected.versions) != 2 || ws.calls != 2 {
		t.Fatal("actual service stage")
	}
	packs := readAllMarkerPacks(t, store, expected.materials)
	original, e := os.Stat(filepath.Join(dir, streamPendingName))
	if e != nil {
		t.Fatal(e)
	}

	// Different genuine published intent is not a proof for this
	// exact pending byte sequence, even for the same own signer/scope.
	altDir := t.TempDir()
	altSvc, altStore := openActualStreamService(t, st, altDir, b, streamedStoreBudget())
	out, e = altSvc.Begin(ctx, &nextmemberflow.StreamBeginRequest{Scope: streamServiceContext(st, access()), Edits: streamServiceCreate([]byte{1, 2, 3}, 3)}, ws)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamPublishedPendingRetained, false)
	alt := readActualServiceIntent(t, st, altStore, access(), b)
	_ = altStore.Close()
	other, e := nexttrust.RecoverPublishedCandidateStreamedCompletion(ctx, completionRemote(t, st), st.delta(t, x.host), access(), alt.wire, b, st.budget.Roots, 1<<20)
	if e != nil || other == nil {
		t.Fatal(e)
	}
	writes := x.r.publicationCounts()
	if other.MatchesIntent(expected.wire) {
		t.Fatal("other proof matches original")
	}
	reject := func(completion *nextmemberlocal.StreamCompletionContext, want error) {
		t.Helper()
		e := store.Run(ctx, func(session *nextmemberlocal.StreamSession) error {
			return session.MarkCompletionWitness(ctx, completion)
		})
		if e == nil || want != nil && !errors.Is(e, want) || x.r.publicationCounts() != writes || ws.calls != 4 {
			t.Fatal("invalid marker accepted/wrote", e)
		}
		streamServicePending(t, store, expected.wire)
		if _, e = os.Stat(filepath.Join(dir, streamMarkerName)); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("unexpected marker", e)
		}
		assertMarkerPacks(t, store, expected.materials, packs)
	}
	reject(nil, artifact.ErrInvalid)
	completion, reads := markerActualContext(t, st, access(), b)
	completion.Transport = &markerSwapRemote{completionCountedTransport: reads, other: alt.binding}
	reject(completion, nexttrust.ErrReference)
	if reads.manifests.Load() != 1 {
		t.Fatal("wrong actual remote manifest not checked")
	}
	completion, reads = markerActualContext(t, st, stale, b)
	reject(completion, nexttrust.ErrCandidatePinIdentity)
	if reads.manifests.Load() != 0 {
		t.Fatal("stale reached prospective remote")
	}
	cmp := routeComparison{s: st}
	path := fmt.Sprintf("/v2/%s/blobs/%s", testDataRepo, expected.shape.Materials[0].Descriptor.Digest)
	for _, corrupt := range []bool{false, true} {
		cmp.withDamagedRetainedObject(t, path, corrupt, func() {
			completion, reads := markerActualContext(t, st, access(), b)
			reject(completion, nil)
			if reads.manifests.Load() != 1 {
				t.Fatal("remote invalid not checked")
			}
		})
	}

	// Cancel after the last actual prospective remote Pack response,
	// before any marker operation.
	canceled, cancel := context.WithCancel(ctx)
	completion, reads = markerActualContext(t, st, access(), b)
	completion.Transport = &markerCancelRemote{completionCountedTransport: reads, cancel: cancel, after: 6}
	e = store.Run(ctx, func(session *nextmemberlocal.StreamSession) error {
		return session.MarkCompletionWitness(canceled, completion)
	})
	cancel()
	if !errors.Is(e, context.Canceled) || reads.blobs.Load() != 6 {
		t.Fatal("cancel before rename", e, reads.blobs.Load())
	}
	streamServicePending(t, store, expected.wire)

	// Actual remote-only verifier is invoked under same stable
	// session lock and exact pending bytes are moved, not copied.
	completion, reads = markerActualContext(t, st, access(), b)
	m0, b0, _ := x.r.counts()
	e = store.Run(ctx, func(session *nextmemberlocal.StreamSession) error {
		return session.MarkCompletionWitness(ctx, completion)
	})
	m1, b1, _ := x.r.counts()
	if e != nil || reads.manifests.Load() != 1 || x.r.publicationCounts() != writes || ws.calls != 4 {
		t.Fatal("actual marker", e, reads.manifests.Load())
	}
	marker, e := os.Stat(filepath.Join(dir, streamMarkerName))
	if e != nil || !os.SameFile(original, marker) {
		t.Fatal("same-file actual marker", e)
	}
	if _, e = os.Stat(filepath.Join(dir, streamPendingName)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("pending not moved", e)
	}
	checkActualMarkedState(t, store, expected.wire)
	assertMarkerPacks(t, store, expected.materials, packs)
	t.Logf("actual same-lock marker after remote proof GET%d/%d; same-file rename, Pack3 retained, zero writes/signer", m1-m0, b1-b0)
	_ = store.Close()

	// Existing service cannot mistake marker for NoPending or start
	// new signing even a delete-only request without Material writes.
	svc, store = openActualStreamService(t, st, dir, b, streamedStoreBudget())
	out, e = svc.Resume(ctx, streamServiceContext(st, access()))
	assertStreamServiceState(t, out, e, nextmemberflow.StreamReviewRequired, true)
	v := expected.versions[0]
	out, e = svc.Begin(ctx, &nextmemberflow.StreamBeginRequest{Scope: streamServiceContext(st, access()), Edits: []nexttrust.CandidateStreamedMemberEdit{{Kind: nexttrust.CandidateMemberDelete, Artifact: v.Artifact, Observed: []nextwire.VersionID{v}}}}, ws)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamReviewRequired, true)
	if ws.calls != 4 || x.r.publicationCounts() != writes {
		t.Fatal("marker allowed ordinary service signing/writes")
	}
	completion, reads = markerActualContext(t, st, access(), b)
	e = store.Run(ctx, func(session *nextmemberlocal.StreamSession) error {
		return session.MarkCompletionWitness(ctx, completion)
	})
	if e != nil || reads.manifests.Load() != 1 {
		t.Fatal("fresh actual idempotent marker", e)
	}
	checkActualMarkedState(t, store, expected.wire)
	assertMarkerPacks(t, store, expected.materials, packs)
	again, e := os.Stat(filepath.Join(dir, streamMarkerName))
	if e != nil || !os.SameFile(marker, again) {
		t.Fatal("idempotence rewrote marker", e)
	}
	_ = store.Close()
	checkActualMarkerDeaths(t, st, access(), expected, packs, b)
	pinAfter, e := st.store.Read(ctx)
	if e != nil || pinAfter == nil || pinAfter.Value != pinBefore.Value || pinAfter.LocalGeneration != pinBefore.LocalGeneration || x.r.publicationCounts() != writes {
		t.Fatal("authority pin or publication changed", e)
	}
}
