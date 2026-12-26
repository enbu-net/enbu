//go:build fixture

package nexttrust_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberflow"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/signing"
)

type cancelAfterLocalMemberSigner struct {
	signing.Signer
	cancel context.CancelFunc
	calls  int
}

func (s *cancelAfterLocalMemberSigner) Sign(domain string, body []byte) ([]byte, error) {
	s.calls++
	sig, err := s.Signer.Sign(domain, body)
	if s.calls == 2 {
		s.cancel()
	}
	return sig, err
}

func TestCandidateLocalMemberServiceBeginResume(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeriesMode(t, true)
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	_, _ = scaleWriterAdmitOwnIdentity(t, st, 1, 203)
	writer, pair := scaleWriterAdmitOwnIdentity(t, st, 2, 204)
	b := nexttrust.CandidateCreationBudget(x.f.budget)
	b.MaxChunks = 4
	b.Fixture.Material.MaxRequests = 6
	b.Fixture.Material.MaxChunks = 8
	before := scaleMemberWriterAccess(t, st, writer, pair)
	chosen, e := nexttrust.SelectCandidateExistingDevice(ctx, st.delta(t, x.host), initial, st.prior, writer.id, b.Fixture)
	if e != nil || chosen == nil {
		t.Fatal(e)
	}
	promote := &nexttrust.CandidateScaleWriterPromotionInput{Expected: before.Expected, Target: *chosen}
	cut, e := nextrepo.PrepareCandidateScaleWriterPromotion(ctx, st.delta(t, x.host), initial, st.prior, promote, x.f.device.signer, x.f.budget)
	if e != nil || cut == nil {
		t.Fatal(e)
	}
	r, retained := ordinaryPlanReader(t, st, cut, len(cut.Bundles))
	auth, e := nexttrust.VerifyCandidatePublishedScaleWriterPromotion(ctx, r, initial, st.prior, promote, &cut.Cut, b.Fixture)
	if e != nil || auth == nil {
		t.Fatal(e)
	}
	st.prior = auth
	st.appendCut(t, cut, retained)
	access := func() *nexttrust.CandidateScaleMemberPublicationAccess {
		t.Helper()
		in := scaleMemberWriterAccess(t, st, writer, pair)
		return &nexttrust.CandidateScaleMemberPublicationAccess{Genesis: in.Genesis, Root: in.Root, Grant: in.Grant, Witness: in.Witness, Expected: in.Expected, Device: in.Device, Identity: in.Identity}
	}
	scope := func() *nextmemberflow.ScopeContext {
		return &nextmemberflow.ScopeContext{Access: access(), Bindings: st.bindings, Routes: st.routes, MaxRoutes: st.routeCount()}
	}
	dir := t.TempDir()
	open := func() *nextmemberlocal.Store {
		t.Helper()
		s, e := nextmemberlocal.Open(dir)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	const pendingLimit = 16 << 20
	store := open()
	defer func() { _ = store.Close() }()
	service := func(s *nextmemberlocal.Store) *nextmemberflow.Service {
		t.Helper()
		v, e := nextmemberflow.New(s, x.host, testControlRepo, testDataRepo, *st.budget, b, pendingLimit)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	svc := service(store)
	ws := &memberWriterCountingSigner{Signer: writer.signer}
	request := &nextmemberflow.BeginRequest{Scope: scope(), Edits: []nexttrust.CandidateMemberEdit{memberWriterCreate("service member B", bytes.Repeat([]byte{0x53}, 8193), true), memberWriterCreate("service member C", []byte("C"), false)}}
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	beforePin, e := st.store.Read(ctx)
	if e != nil || beforePin == nil {
		t.Fatal(e)
	}
	// Two actual cooperating Begins racing for one local pending slot.
	// First holds the lock through stage/unknown write; the second must
	// see pending before any additional protocol or local signature.
	type result struct {
		out *nextmemberflow.MemberOperationResult
		err error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { out, e := svc.Begin(ctx, request, ws); results <- result{out, e} })
	}
	wg.Wait()
	close(results)
	var pending *nextmemberflow.MemberOperationResult
	conflicts := 0
	for got := range results {
		if got.out == nil || got.err == nil {
			t.Fatal("expected exact conflict or unknown", got.out, got.err)
		}
		switch got.out.State {
		case nextmemberflow.MemberPendingUnknown:
			if !errors.Is(got.err, nextfixtureoci.ErrLocalMemberPublicationUnknown) || pending != nil {
				t.Fatal(got.err)
			}
			pending = got.out
		case nextmemberflow.MemberConflict:
			if !errors.Is(got.err, nextmemberlocal.ErrMemberPendingConflict) {
				t.Fatal(got.err)
			}
			conflicts++
		default:
			t.Fatal(got)
		}
	}
	if pending == nil || conflicts != 1 || ws.calls != 2 || len(pending.Versions) != 2 {
		t.Fatal("competing Begin signed or wrong outcome", pending, conflicts, ws.calls)
	}
	raw, e := store.Read(ctx)
	if e != nil || len(raw) == 0 {
		t.Fatal("durable unknown missing", e)
	}
	writes := x.r.publicationCounts()
	stale := scope()
	stale.Access.Expected = before.Expected
	stale.Access.Witness = before.Witness
	if out, e := svc.Resume(ctx, stale); out == nil || out.State != nextmemberflow.MemberReviewRequired || e == nil || writes != x.r.publicationCounts() {
		t.Fatal("stale resume wrote", out, e)
	}
	loaded, e := store.Read(ctx)
	if e != nil || !bytes.Equal(raw, loaded) {
		t.Fatal("stale resume lost exact pending", e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	store = open()
	svc = service(store)
	c := scope()
	// Inspect original prepared root only via fresh actual recovery;
	// the service Resume has no signer or new plaintext edit input.
	recovered, e := nexttrust.RecoverCandidateMemberPending(ctx, st.delta(t, x.host), c.Access, raw, b, pendingLimit)
	if e != nil {
		t.Fatal(e)
	}
	recoveredPlan, e := recovered.Prepared()
	if e != nil {
		t.Fatal(e)
	}
	bundle, loc, e := recoveredPlan.PublicationBundle()
	if e != nil || loc != pending.Locator {
		t.Fatal(e)
	}
	root, e := nexttrust.EncodeCandidateOCIFixtureRoot(&bundle, &loc, st.budget.Roots)
	if e != nil {
		t.Fatal(e)
	}
	m0, b0, _ := x.r.counts()
	beforeResume := x.r.publicationCounts()
	out, e := svc.Resume(ctx, c)
	m1, b1, _ := x.r.counts()
	afterResume := x.r.publicationCounts()
	if e != nil || out == nil || out.State != nextmemberflow.MemberCompleted || out.Locator != pending.Locator || !slices.Equal(out.Versions, pending.Versions) || ws.calls != 2 {
		t.Fatal("fresh service Resume", out, e)
	}
	if _, e = store.Read(ctx); !errors.Is(e, nextmemberlocal.ErrNoMemberPending) {
		t.Fatal("completion did not clean", e)
	}
	t.Logf("actual complete service partial resume GET%d/%d HEAD%d POST%d blobPUT%d manifestPUT%d, no signer", m1-m0, b1-b0, afterResume.heads-beforeResume.heads, afterResume.posts-beforeResume.posts, afterResume.blobPuts-beforeResume.blobPuts, afterResume.manifestPuts-beforeResume.manifestPuts)
	writes = x.r.publicationCounts()
	if out, e = svc.Resume(ctx, c); e != nil || out == nil || out.State != nextmemberflow.MemberNoPending || writes != x.r.publicationCounts() || ws.calls != 2 {
		t.Fatal("empty resume created work", out, e)
	}
	st.bindings = append(st.bindings, root.Binding)

	// Fresh actual signed second intent, then real child death after
	// Stage using parent-authenticated synthetic bytes. Service
	// independently verifies same raw upon reopen, not child's
	// authorization or a mocked network. Server accepts exact manifest
	// then returns an error; later new service Resume does zero writes.
	in := scaleMemberWriterAccess(t, st, writer, pair)
	in.Selected = []nexttrust.CandidateFixtureLocator{loc}
	in.Edits = []nexttrust.CandidateMemberEdit{memberWriterReplace(x.f.creation.Version, "service updated A", []byte("A2"), false), memberWriterDelete(pending.Versions[0])}
	p, e := nexttrust.PrepareCandidateScaleMemberPublication(ctx, st.delta(t, x.host), in, ws, b)
	if e != nil || p == nil {
		t.Fatal(e)
	}
	signed, e := nexttrust.SignCandidateMemberPending(ctx, st.delta(t, x.host), access(), p, ws, b, pendingLimit)
	if e != nil || signed == nil || ws.calls != 4 {
		t.Fatal(e)
	}
	secondRaw, e := signed.Wire()
	if e != nil {
		t.Fatal(e)
	}
	rawFile := filepath.Join(t.TempDir(), "actual-signed-member-service.cbor")
	if e = os.WriteFile(rawFile, secondRaw, 0o600); e != nil {
		t.Fatal(e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	runMemberPendingCrash(t, "stage-after", dir, rawFile)
	store = open()
	svc = service(store)
	x.r.mu.Lock()
	x.r.errorAfterManifestAccepted = true
	x.r.mu.Unlock()
	out, e = svc.Resume(ctx, scope())
	x.r.mu.Lock()
	x.r.errorAfterManifestAccepted = false
	x.r.mu.Unlock()
	if out == nil || out.State != nextmemberflow.MemberPendingUnknown || !errors.Is(e, nextfixtureoci.ErrLocalMemberPublicationUnknown) || ws.calls != 4 {
		t.Fatal("after process death unknown", out, e)
	}
	loaded, e = store.Read(ctx)
	if e != nil || !bytes.Equal(loaded, secondRaw) {
		t.Fatal("after accept error lost pending", e)
	}
	writes = x.r.publicationCounts()
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	store = open()
	svc = service(store)
	m0, b0, _ = x.r.counts()
	final, e := svc.Resume(ctx, scope())
	m1, b1, _ = x.r.counts()
	if e != nil || final == nil || final.State != nextmemberflow.MemberCompleted || final.Locator != out.Locator || !slices.Equal(final.Versions, out.Versions) || writes != x.r.publicationCounts() || ws.calls != 4 {
		t.Fatal("fresh exact accepted retry", final, e)
	}
	t.Logf("actual child staged post-accept service resume GET%d/%d, zero HEAD/POST/PUT/sign", m1-m0, b1-b0)
	if _, e = store.Read(ctx); !errors.Is(e, nextmemberlocal.ErrNoMemberPending) {
		t.Fatal(e)
	}
	// Actual cancellation after the existing protocol+local signer
	// but before atomic stage. No publication is attempted and status
	// does not pretend to know persisted state from an interrupted
	// stage. Fresh store read is independently absent.
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cs := &cancelAfterLocalMemberSigner{Signer: writer.signer, cancel: cancel}
	writes = x.r.publicationCounts()
	uncertain, e := svc.Begin(cancelCtx, &nextmemberflow.BeginRequest{Scope: scope(), Edits: []nexttrust.CandidateMemberEdit{memberWriterCreate("cancelled after intent", []byte("synthetic"), false)}}, cs)
	if e == nil || uncertain == nil || uncertain.State != nextmemberflow.MemberStageUncertain || cs.calls != 2 || writes != x.r.publicationCounts() {
		t.Fatal("stage interruption", uncertain, e)
	}
	if _, e = store.Read(ctx); !errors.Is(e, nextmemberlocal.ErrNoMemberPending) {
		t.Fatal("stage cancellation unexpectedly wrote", e)
	}
	afterPin, e := st.store.Read(ctx)
	if e != nil || afterPin == nil || afterPin.Value != beforePin.Value || afterPin.LocalGeneration != beforePin.LocalGeneration {
		t.Fatal("authority pin changed")
	}
	if _, e = st.store.ReadIssuance(ctx); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(e)
	}
	t.Log("actual service competing Begin one two-signature intent, unknown retains, fresh Resume no signer, actual child stage death + post-accept unknown exact readback no rewrites")
}
