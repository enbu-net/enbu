//go:build fixture

package nexttrust_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberflow"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

func streamServiceContext(st *publicPositionalSeries, in *nexttrust.CandidateScaleMemberWriterInput) *nextmemberflow.ScopeContext {
	return &nextmemberflow.ScopeContext{Access: &nexttrust.CandidateScaleMemberPublicationAccess{Genesis: in.Genesis, Root: in.Root, Grant: in.Grant, Witness: in.Witness, Expected: in.Expected, Device: in.Device, Identity: in.Identity}, Bindings: st.bindings, Routes: st.routes, MaxRoutes: st.routeCount()}
}

func openActualStreamService(t *testing.T, st *publicPositionalSeries, dir string, b nexttrust.CandidateCreationBudget, local nextmemberlocal.StreamBudget) (*nextmemberflow.StreamedService, *nextmemberlocal.StreamStore) {
	t.Helper()
	store, e := nextmemberlocal.OpenStreamStore(dir, local)
	if e != nil {
		t.Fatal(e)
	}
	svc, e := nextmemberflow.NewStreamedService(store, st.x.host, testControlRepo, testDataRepo, *st.budget, b, 1<<20)
	if e != nil {
		_ = store.Close()
		t.Fatal(e)
	}
	return svc, store
}

func streamServicePending(t *testing.T, store *nextmemberlocal.StreamStore, want []byte) []byte {
	t.Helper()
	var raw []byte
	e := store.Run(t.Context(), func(s *nextmemberlocal.StreamSession) error {
		var err error
		raw, err = s.ReadIntent(t.Context())
		return err
	})
	if want == nil {
		if e != nil || len(raw) == 0 {
			t.Fatal("expected retained signed intent", e)
		}
	} else if e != nil || !bytes.Equal(raw, want) {
		t.Fatal("exact signed intent changed", e)
	}
	return raw
}

func streamServiceCreate(value []byte, size uint64) []nexttrust.CandidateStreamedMemberEdit {
	return []nexttrust.CandidateStreamedMemberEdit{{Kind: nexttrust.CandidateMemberCreate, Value: &nexttrust.CandidateStreamedMemberCreate{Metadata: nextwire.Metadata{Name: "stream service synthetic", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Size: size, Reader: bytes.NewReader(value)}}}
}

func assertStreamServiceState(t *testing.T, out *nextmemberflow.StreamOperationResult, e error, want nextmemberflow.StreamOperationState, fail bool) {
	t.Helper()
	if out == nil || out.State != want || (e != nil) != fail {
		t.Fatal("stream service state", out, e, want)
	}
}

type streamServiceAttempt struct {
	out *nextmemberflow.StreamOperationResult
	err error
}

func raceActualStreamBegins(t *testing.T, svc *nextmemberflow.StreamedService, req *nextmemberflow.StreamBeginRequest, signer *memberWriterCountingSigner) *nextmemberflow.StreamOperationResult {
	t.Helper()
	results := make(chan streamServiceAttempt, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { out, e := svc.Begin(t.Context(), req, signer); results <- streamServiceAttempt{out, e} })
	}
	wg.Wait()
	close(results)
	var pending *nextmemberflow.StreamOperationResult
	conflicts := 0
	for r := range results {
		if r.out == nil || r.err == nil {
			t.Fatal("expected conflict or unknown", r.out, r.err)
		}
		switch r.out.State {
		case nextmemberflow.StreamPendingUnknown:
			if pending != nil || !errors.Is(r.err, nextfixtureoci.ErrLocalMemberPublicationUnknown) {
				t.Fatal(r.out, r.err)
			}
			pending = r.out
		case nextmemberflow.StreamConflict:
			if !errors.Is(r.err, nextmemberlocal.ErrStreamStageConflict) {
				t.Fatal(r.err)
			}
			conflicts++
		default:
			t.Fatal(r.out, r.err)
		}
	}
	if pending == nil || conflicts != 1 || signer.calls != 2 {
		t.Fatal("competing streamed Begin signed twice", signer.calls, conflicts)
	}
	return pending
}

// Reuse genuine service-created signed bytes in the existing mechanical
// OS child-death boundary, then re-open fresh actual service and proof.
func checkStreamServiceActualDeaths(t *testing.T, st *publicPositionalSeries, scope *nextmemberflow.ScopeContext, in *nexttrust.CandidateScaleMemberWriterInput, dir string, wire []byte, b nexttrust.CandidateCreationBudget, loc nexttrust.CandidateFixtureLocator) {
	t.Helper()
	store, e := nextmemberlocal.OpenStreamStore(dir, streamedStoreBudget())
	if e != nil {
		t.Fatal(e)
	}
	var descs []nexttrust.CandidateStreamedMaterialDescriptor
	var packs [][]byte
	e = store.Run(t.Context(), func(session *nextmemberlocal.StreamSession) error {
		signed, e := nexttrust.RecoverCandidateStreamedIntent(t.Context(), st.delta(t, st.x.host), in, wire, session, b, st.budget.Roots, 1<<20)
		if e != nil {
			return e
		}
		descs, e = signed.MaterialDescriptors()
		if e != nil {
			return e
		}
		for _, d := range descs {
			raw, e := session.ReadMaterial(t.Context(), d.Object, int(d.WireBytes))
			if e != nil {
				return e
			}
			packs = append(packs, raw)
		}
		return nil
	})
	_ = store.Close()
	if e != nil {
		t.Fatal(e)
	}
	checkStreamServiceRetainedDamage(t, st, scope, dir, wire, descs[0], packs[0], b)
	raw, e := artifact.EncodeBounded(&streamedStoreCrashArgs{Wire: wire, Descs: descs}, streamedStoreCrashBytes)
	if e != nil {
		t.Fatal(e)
	}
	input := filepath.Join(t.TempDir(), "actual-streamed-compact-fixture.cbor")
	if e = os.WriteFile(input, raw, 0o600); e != nil {
		t.Fatal(e)
	}
	for _, after := range []bool{false, true} {
		newDir := t.TempDir()
		streamedStageSeed(t, newDir, descs, packs)
		mode := "intent-before"
		if after {
			mode = "intent-after"
		}
		runStreamedStoreCrash(t, mode, newDir, input)
		svc, s := openActualStreamService(t, st, newDir, b, streamedStoreBudget())
		writes := st.x.r.publicationCounts()
		out, e := svc.Resume(t.Context(), scope)
		if after {
			assertStreamServiceState(t, out, e, nextmemberflow.StreamAlreadyPublishedPendingRetained, false)
			if out.Locator != loc {
				t.Fatal("fresh after death root differs")
			}
			streamServicePending(t, s, wire)
		} else {
			assertStreamServiceState(t, out, e, nextmemberflow.StreamNoPending, false)
		}
		if st.x.r.publicationCounts() != writes {
			t.Fatal("fresh after death wrote")
		}
		_ = s.Close()
	}
}

func checkStreamServiceRetainedDamage(t *testing.T, st *publicPositionalSeries, scope *nextmemberflow.ScopeContext, dir string, wire []byte, d nexttrust.CandidateStreamedMaterialDescriptor, pack []byte, b nexttrust.CandidateCreationBudget) {
	t.Helper()
	svc, store := openActualStreamService(t, st, dir, b, streamedStoreBudget())
	defer func() { _ = store.Close() }()
	writes := st.x.r.publicationCounts()
	digestHex := hex.EncodeToString(d.Object[:])
	local := filepath.Join(dir, "next-candidate-stream-pack-"+digestHex)
	if e := os.Remove(local); e != nil {
		t.Fatal(e)
	}
	out, e := svc.Resume(t.Context(), scope)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamReviewRequired, true)
	streamServicePending(t, store, wire)
	if e = os.WriteFile(local, pack, 0o600); e != nil {
		t.Fatal(e)
	}
	cmp := routeComparison{s: st}
	path := "/v2/" + testDataRepo + "/blobs/sha256:" + digestHex
	for _, corrupt := range []bool{false, true} {
		cmp.withDamagedRetainedObject(t, path, corrupt, func() {
			out, e := svc.Resume(t.Context(), scope)
			assertStreamServiceState(t, out, e, nextmemberflow.StreamPendingUnknown, true)
			streamServicePending(t, store, wire)
		})
	}
	if st.x.r.publicationCounts() != writes {
		t.Fatal("missing local/remote evidence triggered repair")
	}
}

func TestCandidateStreamedServiceActualBeginResumeRetainsPending(t *testing.T) {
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
	beforePromotion := scaleMemberWriterAccess(t, st, writer, writerPair)
	selected, e := nexttrust.SelectCandidateExistingDevice(ctx, st.delta(t, x.host), initial, st.prior, writer.id, b.Fixture)
	if e != nil || selected == nil {
		t.Fatal(e)
	}
	promote := &nexttrust.CandidateScaleWriterPromotionInput{Expected: beforePromotion.Expected, Target: *selected}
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
	scope := func() *nextmemberflow.ScopeContext { return streamServiceContext(st, access()) }
	// Initial two synthetic old values use existing buffered fixture
	// author/transport; streamed service independently verifies bases.
	in := access()
	in.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("service old A", bytes.Repeat([]byte{0x11}, 8193), true), memberWriterCreate("service old B", bytes.Repeat([]byte{0x22}, 4099), true)}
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
	writes := x.r.publicationCounts()
	out, e := svc.Resume(ctx, scope())
	assertStreamServiceState(t, out, e, nextmemberflow.StreamNoPending, false)
	if x.r.publicationCounts() != writes {
		t.Fatal("no pending wrote")
	}
	req := &nextmemberflow.StreamBeginRequest{Scope: scope(), Selected: []nexttrust.CandidateFixtureLocator{first.Locator}, Edits: streamedMemberMixedEdits(first.Versions[0], first.Versions[1])}
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	unknown := raceActualStreamBegins(t, svc, req, ws)
	wire := streamServicePending(t, store, nil)
	writes = x.r.publicationCounts()
	stale := streamServiceContext(st, beforePromotion)
	out, e = svc.Resume(ctx, stale)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamReviewRequired, true)
	wrong := streamServiceContext(st, scaleMemberWriterAccess(t, st, reader, readerPair))
	out, e = svc.Resume(ctx, wrong)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamReviewRequired, true)
	if x.r.publicationCounts() != writes || ws.calls != 2 {
		t.Fatal("stale/other resume wrote")
	}
	streamServicePending(t, store, wire)
	_ = store.Close()

	// A newly constructed actual service + session and independently
	// rebuilt witness is the only recovery input. No signer/new edits.
	svc, store = openActualStreamService(t, st, dir, b, streamedStoreBudget())
	m0, b0, _ := x.r.counts()
	out, e = svc.Resume(ctx, scope())
	assertStreamServiceState(t, out, e, nextmemberflow.StreamPublishedPendingRetained, false)
	m1, b1, _ := x.r.counts()
	complete := x.r.publicationCounts()
	if out.Locator != unknown.Locator || ws.calls != 2 || complete.accepted-writes.accepted != 1 {
		t.Fatal("exact fresh resume")
	}
	t.Logf("actual streamed service fresh retry GET%d/%d HEAD%d POST%d blobPUT%d manifestPUT%d; pending retained", m1-m0, b1-b0, complete.heads-writes.heads, complete.posts-writes.posts, complete.blobPuts-writes.blobPuts, complete.manifestPuts-writes.manifestPuts)
	streamServicePending(t, store, wire)
	out, e = svc.Resume(ctx, scope())
	assertStreamServiceState(t, out, e, nextmemberflow.StreamAlreadyPublishedPendingRetained, false)
	out, e = svc.Begin(ctx, &nextmemberflow.StreamBeginRequest{Scope: scope(), Edits: streamServiceCreate([]byte("must not sign"), 13)}, ws)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamConflict, true)
	if x.r.publicationCounts() != complete || ws.calls != 2 {
		t.Fatal("retained successful stage reused for new Begin")
	}
	streamServicePending(t, store, wire)
	_ = store.Close()
	checkStreamServiceActualDeaths(t, st, scope(), access(), dir, wire, b, unknown.Locator)

	// Separate actual direct Begin succeeds, retains pending and then
	// refuses a new Begin even though exact previous root was published.
	goodDir := t.TempDir()
	svc, store = openActualStreamService(t, st, goodDir, b, streamedStoreBudget())
	req = &nextmemberflow.StreamBeginRequest{Scope: scope(), Edits: streamServiceCreate([]byte("new synthetic"), 13)}
	out, e = svc.Begin(ctx, req, ws)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamPublishedPendingRetained, false)
	if ws.calls != 4 {
		t.Fatal("successful Begin signatures", ws.calls)
	}
	goodWire := streamServicePending(t, store, nil)
	writes = x.r.publicationCounts()
	out, e = svc.Resume(ctx, scope())
	assertStreamServiceState(t, out, e, nextmemberflow.StreamAlreadyPublishedPendingRetained, false)
	if x.r.publicationCounts() != writes {
		t.Fatal("already exact wrote")
	}
	streamServicePending(t, store, goodWire)
	_ = store.Close()

	// A separate actual server-accepted manifest with error remains
	// pending until fresh service independently reads existing root.
	postDir := t.TempDir()
	svc, store = openActualStreamService(t, st, postDir, b, streamedStoreBudget())
	req = &nextmemberflow.StreamBeginRequest{Scope: scope(), Edits: streamServiceCreate([]byte("post accept"), 11)}
	x.r.mu.Lock()
	x.r.errorAfterManifestAccepted = true
	x.r.mu.Unlock()
	out, e = svc.Begin(ctx, req, ws)
	x.r.mu.Lock()
	x.r.errorAfterManifestAccepted = false
	x.r.mu.Unlock()
	assertStreamServiceState(t, out, e, nextmemberflow.StreamPendingUnknown, true)
	postLoc := out.Locator
	postWire := streamServicePending(t, store, nil)
	_ = store.Close()
	writes = x.r.publicationCounts()
	svc, store = openActualStreamService(t, st, postDir, b, streamedStoreBudget())
	out, e = svc.Resume(ctx, scope())
	assertStreamServiceState(t, out, e, nextmemberflow.StreamAlreadyPublishedPendingRetained, false)
	if x.r.publicationCounts() != writes || out.Locator != postLoc || ws.calls != 6 {
		t.Fatal("post accept fresh Resume rewrote")
	}
	streamServicePending(t, store, postWire)
	_ = store.Close()
	checkStreamServiceLocalFailures(t, st, scope(), writer.signer, b)

	pinAfter, e := st.store.Read(ctx)
	if e != nil || pinAfter == nil || pinAfter.Value != pinBefore.Value || pinAfter.LocalGeneration != pinBefore.LocalGeneration {
		t.Fatal("authority pin moved", e)
	}
}

func checkStreamServiceLocalFailures(t *testing.T, st *publicPositionalSeries, scope *nextmemberflow.ScopeContext, signer signing.Signer, b nexttrust.CandidateCreationBudget) {
	t.Helper()
	writes := st.x.r.publicationCounts()
	// Short stream after a full actual ciphertext Pack leaves an
	// orphan; NoPending Resume does not silently sign/create/delete.
	dir := t.TempDir()
	svc, store := openActualStreamService(t, st, dir, b, streamedStoreBudget())
	ws := &memberWriterCountingSigner{Signer: signer}
	plain := bytes.Repeat([]byte{0x71}, int(nextwire.MaterialChunkBytes))
	out, e := svc.Begin(t.Context(), &nextmemberflow.StreamBeginRequest{Scope: scope, Edits: streamServiceCreate(plain, uint64(len(plain))+1)}, ws)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamStageUncertain, true)
	entries, e := os.ReadDir(dir)
	if e != nil {
		t.Fatal(e)
	}
	packs := 0
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "next-candidate-stream-pack-") {
			packs++
		}
	}
	if packs != 1 || ws.calls != 0 {
		t.Fatal("short stream orphan/signer", packs, ws.calls)
	}
	out, e = svc.Resume(t.Context(), scope)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamNoPending, false)
	entries, e = os.ReadDir(dir)
	if e != nil {
		t.Fatal(e)
	}
	remaining := 0
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "next-candidate-stream-pack-") {
			remaining++
		}
	}
	if remaining != packs {
		t.Fatal("orphan cleanup")
	}
	_ = store.Close()
	// A cancellation after own signed intent generation may leave
	// encrypted Pack but no accepted pending. No provider writes.
	dir = t.TempDir()
	svc, store = openActualStreamService(t, st, dir, b, streamedStoreBudget())
	ctx, cancel := context.WithCancel(t.Context())
	cs := &cancelAfterLocalMemberSigner{Signer: signer, cancel: cancel}
	out, e = svc.Begin(ctx, &nextmemberflow.StreamBeginRequest{Scope: scope, Edits: streamServiceCreate([]byte{1, 2, 3}, 3)}, cs)
	cancel()
	assertStreamServiceState(t, out, e, nextmemberflow.StreamStageUncertain, true)
	if cs.calls != 2 {
		t.Fatal("expected cancellation after second signature", cs.calls)
	}
	out, e = svc.Resume(t.Context(), scope)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamNoPending, false)
	_ = store.Close()
	// Actual successful preparation/signing followed by local compact
	// intent budget refusal must leave no claimed pending or remote write.
	dir = t.TempDir()
	limited := streamedStoreBudget()
	limited.MaxIntentBytes = 1
	svc, store = openActualStreamService(t, st, dir, b, limited)
	capped := &memberWriterCountingSigner{Signer: signer}
	out, e = svc.Begin(t.Context(), &nextmemberflow.StreamBeginRequest{Scope: scope, Edits: streamServiceCreate([]byte{1, 2, 3}, 3)}, capped)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamStageUncertain, true)
	if capped.calls != 2 {
		t.Fatal("local intent stage budget", capped.calls)
	}
	out, e = svc.Resume(t.Context(), scope)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamNoPending, false)
	_ = store.Close()
	// A malformed present intent blocks Begin and Resume never sees
	// decoded authority or chooses fresh writes.
	dir = t.TempDir()
	if e = os.WriteFile(filepath.Join(dir, "next-candidate-stream-member-intent.cbor"), []byte{0xff}, 0o600); e != nil {
		t.Fatal(e)
	}
	svc, store = openActualStreamService(t, st, dir, b, streamedStoreBudget())
	out, e = svc.Begin(t.Context(), &nextmemberflow.StreamBeginRequest{Scope: scope, Edits: streamServiceCreate([]byte{1}, 1)}, ws)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamConflict, true)
	out, e = svc.Resume(t.Context(), scope)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamReviewRequired, true)
	if ws.calls != 0 || st.x.r.publicationCounts() != writes {
		t.Fatal("invalid local stage wrote/signed")
	}
	streamServicePending(t, store, []byte{0xff})
	_ = store.Close()
}
