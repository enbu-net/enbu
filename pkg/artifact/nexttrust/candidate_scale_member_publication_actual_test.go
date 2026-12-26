package nexttrust_test

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/opencontainers/go-digest"
)

func TestCandidateScaleMemberPublicationExactRetryAndUnknown(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeriesMode(t, true)
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	reader, readerPair := scaleWriterAdmitOwnIdentity(t, st, 1, 203)
	writer, writerPair := scaleWriterAdmitOwnIdentity(t, st, 2, 204)
	b := nexttrust.CandidateCreationBudget(x.f.budget)
	b.MaxChunks = 4
	b.Fixture.Material.MaxRequests = 6
	b.Fixture.Material.MaxChunks = 8
	selected, e := nexttrust.SelectCandidateExistingDevice(ctx, st.delta(t, x.host), initial, st.prior, writer.id, b.Fixture)
	if e != nil || selected == nil {
		t.Fatal(e)
	}
	position, e := st.prior.Value()
	if e != nil {
		t.Fatal(e)
	}
	promote := &nexttrust.CandidateScaleWriterPromotionInput{Expected: position, Target: *selected}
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
	pinBefore, e := st.store.Read(ctx)
	if e != nil || pinBefore == nil {
		t.Fatal(e)
	}
	in := scaleMemberWriterAccess(t, st, writer, writerPair)
	in.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("actual publication B", bytes.Repeat([]byte{0x4a}, 8193), true), memberWriterCreate("actual publication C", []byte("C"), false)}
	access := &nexttrust.CandidateScaleMemberPublicationAccess{Genesis: in.Genesis, Root: in.Root, Grant: in.Grant, Witness: in.Witness, Expected: in.Expected, Device: in.Device, Identity: in.Identity}
	ws := &memberWriterCountingSigner{Signer: writer.signer}
	writes := x.r.publicationCounts()
	p, e := nexttrust.PrepareCandidateScaleMemberPublication(ctx, st.delta(t, x.host), in, ws, b)
	if e != nil || p == nil || ws.calls != 1 || writes != x.r.publicationCounts() {
		t.Fatal("prepared candidate", e)
	}
	bundle, loc, e := p.PublicationBundle()
	if e != nil || len(bundle.Objects) != 3 {
		t.Fatal(e)
	}
	encoded, e := nexttrust.EncodeCandidateOCIFixtureRoot(&bundle, &loc, st.budget.Roots)
	if e != nil {
		t.Fatal(e)
	}
	// Detached returned bytes cannot change the opaque plan.
	bundle.Objects[0][0] ^= 1
	pub, e := nextfixtureoci.NewLocalScaleMemberPublisher(x.host, testControlRepo, testDataRepo, *st.budget)
	if e != nil {
		t.Fatal(e)
	}
	write := func(a *nexttrust.CandidateScaleMemberPublicationAccess, p *nexttrust.PreparedScaleMemberPublication) (*nextfixtureoci.LocalMemberPublicationResult, error) {
		return pub.Publish(ctx, a, p, st.bindings, st.routes, st.routeCount(), b)
	}
	reject := func(a *nexttrust.CandidateScaleMemberPublicationAccess, p *nexttrust.PreparedScaleMemberPublication, want error) {
		t.Helper()
		before := x.r.publicationCounts()
		out, e := write(a, p)
		if out != nil || e == nil || want != nil && !errors.Is(e, want) || before != x.r.publicationCounts() {
			t.Fatal("invalid prepared write", out, e)
		}
	}
	bad := *access
	bad.Expected.Anchor = initial.Anchor.Owner
	reject(&bad, p, nexttrust.ErrCandidatePinIdentity)
	bad = *access
	bad.Grant.Manifest[0] ^= 1
	reject(&bad, p, nexttrust.ErrCandidatePinIdentity)
	bad = *access
	bad.Identity = readerPair.Identity
	reject(&bad, p, artifact.ErrAuthority)
	bad = *access
	bad.Device = reader.id
	reject(&bad, p, nexttrust.ErrCandidatePinIdentity)
	reject(access, &nexttrust.PreparedScaleMemberPublication{}, artifact.ErrInvalid)
	tiny := *st.budget
	tiny.MaxPublishedBytes = 1
	limited, e := nextfixtureoci.NewLocalScaleMemberPublisher(x.host, testControlRepo, testDataRepo, tiny)
	if e != nil {
		t.Fatal(e)
	}
	if out, e := limited.Publish(ctx, access, p, st.bindings, st.routes, st.routeCount(), b); out != nil || e == nil || x.r.publicationCounts() != writes {
		t.Fatal("impossible budget wrote", e)
	}
	// Exact prepared pending bytes verified. A dropped actual new blob
	// causes publication refusal/unknown, not a newly signed fallback.
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	out, e := write(access, p)
	if !errors.Is(e, nextfixtureoci.ErrLocalMemberPublicationUnknown) || out == nil || out.State != nextfixtureoci.LocalMemberPublicationUnknown || out.Locator != loc || ws.calls != 1 {
		t.Fatal("unknown partial publish", out, e)
	}
	partial := x.r.publicationCounts()
	m0, b0, _ := x.r.counts()
	out, e = write(access, p)
	m1, b1, _ := x.r.counts()
	complete := x.r.publicationCounts()
	if e != nil || out == nil || out.State != nextfixtureoci.LocalMemberPublished || out.Locator != loc || ws.calls != 1 || complete.accepted-partial.accepted != 1 {
		t.Fatal("exact retry", out, e)
	}
	t.Logf("member immutable missing-blob retry GET%d/%d HEAD%d POST%d blobPUT%d manifestPUT%d", m1-m0, b1-b0, complete.heads-partial.heads, complete.posts-partial.posts, complete.blobPuts-partial.blobPuts, complete.manifestPuts-partial.manifestPuts)
	m0, b0, _ = x.r.counts()
	out, e = write(access, p)
	m1, b1, _ = x.r.counts()
	if e != nil || out == nil || out.State != nextfixtureoci.LocalMemberAlreadyPublished || out.Locator != loc || ws.calls != 1 || complete != x.r.publicationCounts() {
		t.Fatal("exact existing readback must not write", out, e)
	}
	t.Logf("exact existing retry GET%d/%d, zero HEAD or PUT/POST", m1-m0, b1-b0)
	st.bindings = append(st.bindings, encoded.Binding)
	// Exact manifest still present but selected ciphertext is absent.
	// A 404 on the blob is not manifest absence and cannot trigger
	// rewriting this already-present root.
	cmp := routeComparison{s: st}
	chunkPath := fmt.Sprintf("/v2/%s/blobs/%s", testDataRepo, digest.FromBytes(bundle.Objects[2]))
	cmp.withDamagedRetainedObject(t, chunkPath, false, func() {
		out, e := write(access, p)
		if !errors.Is(e, nextfixtureoci.ErrLocalMemberPublicationUnknown) || out == nil || out.State != nextfixtureoci.LocalMemberPublicationUnknown || complete != x.r.publicationCounts() {
			t.Fatal("missing existing exact blob wrote or succeeded", out, e)
		}
	})

	// New separately signed direct Commit selected exact prior member
	// source. Server accepts the exact manifest but returns failure.
	versions, e := p.Versions()
	if e != nil || len(versions) != 2 {
		t.Fatal(e)
	}
	in.Selected = []nexttrust.CandidateFixtureLocator{loc}
	in.Edits = []nexttrust.CandidateMemberEdit{
		memberWriterReplace(x.f.creation.Version, "publication replace existing A", []byte("updated A"), false),
		memberWriterDelete(versions[0]),
		memberWriterCreate("actual post-accept response", []byte("synthetic"), false),
	}
	p2, e := nexttrust.PrepareCandidateScaleMemberPublication(ctx, st.delta(t, x.host), in, ws, b)
	if e != nil || p2 == nil || ws.calls != 2 {
		t.Fatal(e)
	}
	bundle2, loc2, e := p2.PublicationBundle()
	if e != nil {
		t.Fatal(e)
	}
	root2, e := nexttrust.EncodeCandidateOCIFixtureRoot(&bundle2, &loc2, st.budget.Roots)
	if e != nil {
		t.Fatal(e)
	}
	before := x.r.publicationCounts()
	// Independently recheck both observed old bases and both new values;
	// an impossible combined read budget refuses before any write.
	tight := b
	tight.Fixture.Material.MaxRequests = 3
	if out, e := pub.Publish(ctx, access, p2, st.bindings, st.routes, st.routeCount(), tight); out != nil || e == nil || before != x.r.publicationCounts() || ws.calls != 2 {
		t.Fatal("combined material budget wrote", out, e)
	}
	x.r.mu.Lock()
	x.r.errorAfterManifestAccepted = true
	x.r.mu.Unlock()
	out, e = write(access, p2)
	x.r.mu.Lock()
	x.r.errorAfterManifestAccepted = false
	x.r.mu.Unlock()
	after := x.r.publicationCounts()
	if !errors.Is(e, nextfixtureoci.ErrLocalMemberPublicationUnknown) || out == nil || out.State != nextfixtureoci.LocalMemberPublicationUnknown || out.Locator != loc2 || after.accepted <= before.accepted || ws.calls != 2 {
		t.Fatal("accepted root response error must be unknown", out, e)
	}
	m0, b0, _ = x.r.counts()
	out, e = write(access, p2)
	m1, b1, _ = x.r.counts()
	if e != nil || out == nil || out.State != nextfixtureoci.LocalMemberAlreadyPublished || out.Locator != loc2 || after != x.r.publicationCounts() || ws.calls != 2 {
		t.Fatal("accepted exact root readback", out, e)
	}
	t.Logf("server accepted before error; exact three-edit readback GET%d/%d, accepted manifests%d, zero retry HEAD/POST/PUT/sign", m1-m0, b1-b0, after.accepted-before.accepted)
	// Corrupt physically present manifest. Unknown not retry/write
	// permission, and no in-memory bytes substituted for actual.
	st.bindings = append(st.bindings, root2.Binding)
	path := historicalFixtureManifestPath(t, st.bindings, loc2)
	cmp.withDamagedRetainedObject(t, path, true, func() {
		out, e := write(access, p2)
		if !errors.Is(e, nextfixtureoci.ErrLocalMemberPublicationUnknown) || out == nil || out.State != nextfixtureoci.LocalMemberPublicationUnknown || after != x.r.publicationCounts() {
			t.Fatal("corrupt existing root wrote or succeeded", out, e)
		}
	})
	pinAfter, e := st.store.Read(ctx)
	if e != nil || pinAfter == nil || pinAfter.Value != pinBefore.Value || pinAfter.LocalGeneration != pinBefore.LocalGeneration {
		t.Fatal("pin moved", e)
	}
	if _, e = st.store.ReadIssuance(ctx); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(e)
	}
}
