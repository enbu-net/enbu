package nexttrust_test

import (
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/fxamacker/cbor/v2"
	"github.com/opencontainers/go-digest"
)

type signedLocalCheckpointFixture struct {
	bindings  []nexttrust.CandidateOCIRootBinding
	first     *nexttrust.CandidateCutPlan
	retained  map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator
	authority *nexttrust.CandidateScaleAuthorityReceipt
	prepared  *nexttrust.CandidateSignedLocalCheckpoint
	receipt   *nexttrust.CandidatePinReceipt
	x         *actualScaleOutboxFixture
	wire      []byte
	state     nexttrust.CandidatePinState
	access    nexttrust.CandidatePinnedCheckpointAccess
	delta     *nexttrust.CandidateDeltaFixtureReader
}

func buildSignedLocalCheckpointFixture(t *testing.T) *signedLocalCheckpointFixture {
	t.Helper()
	ctx := t.Context()
	x := buildActualScaleOutboxMaterialFixture(t, true)
	plan, retained, prepared := x.prepare(t)
	store, err := nextpinlocal.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err = store.Commit(ctx, x.genesis, 0); err != nil {
		t.Fatal(err)
	}
	initial := &x.f.input.Initial
	routes := []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}}
	svc, err := nextissuancelocal.NewMembership(store, x.host, testControlRepo, testDataRepo, x.bindings, *x.budget)
	if err != nil {
		t.Fatal(err)
	}
	req := &nextissuancelocal.ScaleAdmissionContext{Initial: initial, Prior: x.authority, Admission: x.input, PriorRoutes: routes, Retained: retained, MaxRoutes: len(retained)}
	issued, err := svc.BeginScaleAdmission(ctx, prepared, req, x.f.budget.Fixture, 1)
	if err != nil {
		t.Fatal(err)
	}
	current, err := issued.Receipt.ScaleAuthority()
	if err != nil {
		t.Fatal(err)
	}
	card := x.f.device.wire
	signed, err := nexttrust.PrepareCandidateSignedLocalCheckpoint(issued.Pin, issued.Receipt, current, card, x.f.device.signer)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := signed.Wire()
	if err != nil {
		t.Fatal(err)
	}
	if got, e := signed.State(); e != nil || got != *issued.Pin {
		t.Fatal(got, e)
	}
	wrong, _ := fixtureDeviceSeed(t, 203)
	if got, e := nexttrust.PrepareCandidateSignedLocalCheckpoint(issued.Pin, issued.Receipt, current, card, wrong.signer); got != nil || e == nil {
		t.Fatal("wrong signer", got, e)
	}
	if got, e := nexttrust.PrepareCandidateSignedLocalCheckpoint(issued.Pin, issued.Receipt, current, wrong.wire, x.f.device.signer); got != nil || e == nil {
		t.Fatal("wrong card", got, e)
	}
	if got, e := nexttrust.PrepareCandidateSignedLocalCheckpoint(issued.Pin, x.genesis, current, card, x.f.device.signer); got != nil || e == nil {
		t.Fatal("mismatched pin receipt", got, e)
	}
	if got, e := nexttrust.PrepareCandidateSignedLocalCheckpoint(issued.Pin, issued.Receipt, x.authority, card, x.f.device.signer); got != nil || e == nil {
		t.Fatal("mismatched authority evidence", got, e)
	}
	p := *issued.Pin
	p.LocalGeneration++
	if got, e := nexttrust.PrepareCandidateSignedLocalCheckpoint(&p, issued.Receipt, current, card, x.f.device.signer); got != nil || e == nil {
		t.Fatal("wrong local generation", got, e)
	}
	bindings := slices.Clone(x.bindings)
	locs := []nexttrust.CandidateFixtureLocator{plan.Cut.Anchor, plan.Cut.Snapshot, plan.Cut.Coverage}
	for i := range plan.Bundles {
		encoded, e := nexttrust.EncodeCandidateOCIFixtureRoot(&plan.Bundles[i], &locs[i], x.budget.Roots)
		if e != nil {
			t.Fatal(e)
		}
		bindings = append(bindings, encoded.Binding)
	}
	routes = append(routes, nexttrust.CandidateDeltaControlBinding{Full: plan.Cut.Anchor, Owned: plan.Cut.Anchor, Retained: retained})
	base, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, bindings, x.budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(base, routes, len(retained))
	if err != nil {
		t.Fatal(err)
	}
	access := nexttrust.CandidatePinnedCheckpointAccess{Genesis: initial.Genesis, Root: initial.Root, Grant: initial.Grant, Device: initial.Device, Identity: initial.Identity}
	return &signedLocalCheckpointFixture{x: x, wire: wire, state: *issued.Pin, access: access, delta: delta, prepared: signed, receipt: issued.Receipt, first: plan, retained: retained, authority: current, bindings: bindings}
}
func (s *signedLocalCheckpointFixture) retireOld(t *testing.T) {
	t.Helper()
	removed := 0
	s.x.r.mu.Lock()
	for _, binding := range s.x.bindings {
		loc := binding.Locator
		switch loc.Role {
		case nexttrust.CandidateFixtureJoinRequest, nexttrust.CandidateFixtureCommitRoot, nexttrust.CandidateFixtureSnapshotRoot, nexttrust.CandidateFixtureCoverageRoot:
			path := "/v2/" + fixtureOCIRepository(&loc) + "/manifests/sha256:" + hex.EncodeToString(binding.Manifest[:])
			if _, ok := s.x.r.responses[path]; ok {
				delete(s.x.r.responses, path)
				removed++
			}
		case nexttrust.CandidateFixtureRootRecord, nexttrust.CandidateFixtureGrantRecord, nexttrust.CandidateFixtureAnchorControl, nexttrust.CandidateFixtureCoverageCarry:
		}
	}
	s.x.r.mu.Unlock()
	if removed != 4 {
		t.Fatal(removed)
	}
}
func (s *signedLocalCheckpointFixture) read(t *testing.T, wire []byte, expected *nexttrust.CandidatePinState) (*nexttrust.CandidatePinnedCheckpointObservation, error) {
	t.Helper()
	return nexttrust.ReadCandidateSignedLocalCheckpoint(t.Context(), s.delta, &s.access, expected, wire, &s.x.f.creation.Version, s.x.f.budget.Fixture)
}
func TestCandidateSignedLocalCheckpointExactFreshReadAfterGC(t *testing.T) {
	t.Parallel()
	s := buildSignedLocalCheckpointFixture(t)
	// No retained in-process authority/Anchor proof is passed to this read.
	// The separately created local signed bytes and expected local state
	// are the only prior observation. The transport repeats actual checks.
	s.retireOld(t)
	m0, b0, o0 := s.x.r.counts()
	before := s.x.r.publicationCounts()
	out, err := s.read(t, s.wire, &s.state)
	want := artifact.Digest(sha512.Sum384(s.x.f.data))
	if err != nil || out.Pin != s.state.Value || !out.CanRead || !out.CanWrite || out.Material == nil || out.Material.Digest != want || out.Material.VerifiedBytes != uint64(len(s.x.f.data)) || out.Material.FetchedChunks != 2 || out.IndexedHistoryPages != 1 {
		t.Fatal(out, err)
	}
	m1, b1, o1 := s.x.r.counts()
	if o1 != o0 || s.x.r.publicationCounts() != before {
		t.Fatal("reopen wrote")
	}
	t.Logf("signed exact local-state reopen %d envelope bytes GET %d manifests/%d blobs (two material chunks; old data roots absent)", len(s.wire), m1-m0, b1-b0)
	// A retained owner record needed by the actual current selected
	// control path cannot be replaced by the local signed observation.
	ownerRecord := s.x.f.bundles[2].Objects[0]
	ownerBlob := "/v2/" + testControlRepo + "/blobs/" + digest.FromBytes(ownerRecord).String()
	s.x.r.mu.Lock()
	saved, ok := s.x.r.responses[ownerBlob]
	delete(s.x.r.responses, ownerBlob)
	s.x.r.mu.Unlock()
	if !ok {
		t.Fatal("expected actual historical owner record")
	}
	if got, e := s.read(t, s.wire, &s.state); got != nil || e == nil {
		t.Fatal("missing selected actual prior owner record accepted", got, e)
	}
	s.x.r.mu.Lock()
	s.x.r.responses[ownerBlob] = saved
	s.x.r.mu.Unlock()
	if got, e := s.read(t, s.wire, &s.state); got == nil || e != nil {
		t.Fatal(got, e)
	}
}
func TestCandidateSignedLocalCheckpointRejectsCorruptWrongPinOrIdentity(t *testing.T) {
	t.Parallel()
	s := buildSignedLocalCheckpointFixture(t)
	v, err := nexttrust.VerifyCandidateSignedLocalCheckpoint(s.wire, s.x.f.device.wire, &s.state)
	if err != nil {
		t.Fatal(err)
	}
	if p, e := v.State(); e != nil || p != s.state {
		t.Fatal(p, e)
	}
	copyWire, err := v.Wire()
	if err != nil {
		t.Fatal(err)
	}
	copyWire[len(copyWire)-1] ^= 1
	if got, e := nexttrust.VerifyCandidateSignedLocalCheckpoint(copyWire, s.x.f.device.wire, &s.state); got != nil || e == nil {
		t.Fatal("signature changed", got, e)
	}
	if got, e := s.read(t, copyWire, &s.state); got != nil || e == nil {
		t.Fatal("signature changed read", got, e)
	}
	for _, bad := range [][]byte{s.wire[:len(s.wire)-1], append(slices.Clone(s.wire), 0), nil} {
		if got, e := nexttrust.VerifyCandidateSignedLocalCheckpoint(bad, s.x.f.device.wire, &s.state); got != nil || e == nil {
			t.Fatal("malformed envelope accepted", got, e)
		}
	}
	v1, err := nexttrust.EncodeCandidatePinState(&s.state, nexttrust.CandidateSignedCheckpointMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	if got, e := s.read(t, v1, &s.state); got != nil || e == nil {
		t.Fatal("v1 no baseline", got, e)
	}
	p := s.state
	p.LocalGeneration++
	if got, e := s.read(t, s.wire, &p); got != nil || e == nil {
		t.Fatal("mismatched pin generation", got, e)
	}
	p = s.state
	p.Value.Anchor.Object[0] ^= 1
	if got, e := s.read(t, s.wire, &p); got != nil || e == nil {
		t.Fatal("mismatched exact pin", got, e)
	}
	wrong, pair := fixtureDeviceSeed(t, 203)
	if got, e := nexttrust.VerifyCandidateSignedLocalCheckpoint(s.wire, wrong.wire, &s.state); got != nil || e == nil {
		t.Fatal("wrong verifying card", got, e)
	}
	badAccess := s.access
	badAccess.Identity = pair.Identity
	if got, e := nexttrust.ReadCandidateSignedLocalCheckpoint(t.Context(), s.delta, &badAccess, &s.state, s.wire, nil, s.x.f.budget.Fixture); got != nil || e == nil {
		t.Fatal("wrong reader identity accepted", got, e)
	}
	p = s.state
	p.Value.Device = nextwire.DeviceID{11}
	if got, e := s.read(t, s.wire, &p); got != nil || e == nil {
		t.Fatal("mismatched device", got, e)
	}
}

func TestCandidateSignedLocalCheckpointValidSignatureDoesNotExcuseMalformedBaseline(t *testing.T) {
	t.Parallel()
	s := buildSignedLocalCheckpointFixture(t)
	var envelope [][]byte
	maxBytes := nexttrust.CandidateSignedCheckpointMaxBytes
	if err := artifact.DecodeBounded(s.wire, &envelope, maxBytes); err != nil || len(envelope) != 2 {
		t.Fatal(err, len(envelope))
	}
	// Independently verify the exact local domain and canonical bytes
	// using the actual device card, not a result returned by the helper.
	if err := signing.Verify(s.x.f.device.card.Key, "enbu.next.local-checkpoint.v1", envelope[0], envelope[1]); err != nil {
		t.Fatal(err)
	}
	if err := signing.Verify(s.x.f.device.card.Key, "enbu.sig.v1", envelope[0], envelope[1]); err == nil {
		t.Fatal("local signature accepted in protocol domain")
	}
	var body []cbor.RawMessage
	if err := artifact.DecodeBounded(envelope[0], &body, maxBytes); err != nil || len(body) != 6 {
		t.Fatal(err, len(body))
	}
	var owners []cbor.RawMessage
	if err := artifact.DecodeBounded(body[5], &owners, maxBytes); err != nil || len(owners) != 2 {
		t.Fatal(err, len(owners))
	}
	duplicate, err := artifact.EncodeBounded([]cbor.RawMessage{owners[0], owners[0]}, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, malformed := range []struct {
		index int
		raw   cbor.RawMessage
	}{
		{0, cbor.RawMessage{2}}, // unknown schema
		{2, cbor.RawMessage{0}}, // unknown own baseline
		{3, body[4]},            // Snapshot used in place of Anchor
		{5, duplicate},          // repeated owner position
	} {
		bad := slices.Clone(body)
		bad[malformed.index] = malformed.raw
		raw, e := artifact.EncodeBounded(bad, maxBytes)
		if e != nil {
			t.Fatal(e)
		}
		sig, e := s.x.f.device.signer.Sign("enbu.next.local-checkpoint.v1", raw)
		if e != nil {
			t.Fatal(e)
		}
		if e = signing.Verify(s.x.f.device.card.Key, "enbu.next.local-checkpoint.v1", raw, sig); e != nil {
			t.Fatal(e)
		}
		wire, e := artifact.EncodeBounded([][]byte{raw, sig}, maxBytes)
		if e != nil {
			t.Fatal(e)
		}
		if got, e := nexttrust.VerifyCandidateSignedLocalCheckpoint(wire, s.x.f.device.wire, &s.state); got != nil || e == nil {
			t.Fatal("structurally malformed but signed local checkpoint accepted", malformed.index, got, e)
		}
	}
}

// Separate explicit signed store namespace using the actual checked
// loopback publication receipts. It is not a migration of the existing
// v1 publication service or a duplicated authoritative production pin.
func TestCandidateSignedLocalCheckpointReopenActualPersistedEnvelopeAfterGC(t *testing.T) {
	t.Parallel()
	f := buildSignedLocalCheckpointFixture(t)
	card := f.x.f.device.wire
	dir := t.TempDir()
	store, err := nextpinlocal.OpenSignedCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	gen, changed, err := nexttrust.ApplyCandidatePin(nil, f.x.genesis, 0)
	if err != nil || !changed {
		t.Fatal(gen, changed, err)
	}
	prepared, err := nexttrust.PrepareCandidateSignedLocalCheckpoint(gen, f.x.genesis, f.x.authority, card, f.x.f.device.signer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Commit(t.Context(), f.x.genesis, prepared, card, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Commit(t.Context(), f.receipt, f.prepared, card, 1); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	f.retireOld(t)
	fresh, err := nextpinlocal.OpenSignedCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fresh.Close() })
	signed, err := fresh.Read(t.Context(), card, nil)
	if err != nil {
		t.Fatal(err)
	}
	state, err := signed.State()
	if err != nil || state != f.state {
		t.Fatal(state, err)
	}
	raw, err := signed.Wire()
	if err != nil || !slices.Equal(raw, f.wire) {
		t.Fatal("persisted envelope differs", err)
	}
	m0, b0, o0 := f.x.r.counts()
	before := f.x.r.publicationCounts()
	out, err := f.read(t, raw, &state)
	if err != nil || out.Pin != state.Value || out.Material == nil || out.Material.Digest != artifact.Digest(sha512.Sum384(f.x.f.data)) || out.Material.FetchedChunks != 2 {
		t.Fatal(out, err)
	}
	m1, b1, o1 := f.x.r.counts()
	if o1 != o0 || f.x.r.publicationCounts() != before || m1-m0 != 5 || b1-b0 != 16 {
		t.Fatal(m1-m0, b1-b0, o1-o0)
	}
	t.Logf("fresh signed store after close/reopen + old data GC GET %d manifests/%d blobs, identical persisted bytes and actual selected material", m1-m0, b1-b0)
}

// Actual loopback v4 same-person approval exercises the signed store's
// exact pending kind/position and independent publication receipt.
// This does not register the existing application service in signed mode.
func TestCandidateSignedCheckpointActualV4AdmissionPendingAndRetry(t *testing.T) {
	t.Parallel()
	f := buildSignedLocalCheckpointFixture(t)
	ctx := t.Context()
	x := f.x
	card := x.f.device.wire
	store, err := nextpinlocal.OpenSignedCheckpoint(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	gen, changed, err := nexttrust.ApplyCandidatePin(nil, x.genesis, 0)
	if err != nil || !changed {
		t.Fatal(gen, changed, err)
	}
	p, err := nexttrust.PrepareCandidateSignedLocalCheckpoint(gen, x.genesis, x.authority, card, x.f.device.signer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Commit(ctx, x.genesis, p, card, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Commit(ctx, f.receipt, f.prepared, card, 1); err != nil {
		t.Fatal(err)
	}
	second := buildActualScaleSecondOutbox(t, x, f.first, f.retained, f.authority, true)
	other := buildActualScaleSecondOutbox(t, x, f.first, f.retained, f.authority, false)
	beforeWrites := x.r.publicationCounts()
	pending, err := store.StageIssuance(ctx, second.prepared, card, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got, e := store.StageIssuance(ctx, other.prepared, card, 2); got != nil || !errors.Is(e, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal("v3 operation replaces actual v4 pending", got, e)
	}
	if x.r.publicationCounts() != beforeWrites {
		t.Fatal("local stage wrote provider")
	}
	exact := pending.Wire()
	locs := []nexttrust.CandidateFixtureLocator{second.plan.Cut.Anchor, second.plan.Cut.Snapshot, second.plan.Cut.Coverage}
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	if result, e := x.pub.Publish(ctx, second.plan.Bundles, locs, second.budget); e == nil || result != nil {
		t.Fatal("expected real partial publication failure", result, e)
	}
	partialWrites := x.r.publicationCounts()
	// A failed transport receipt or missing independent proof cannot
	// clear the actual signed prior state or pending plan.
	if got, e := store.CompleteIssuance(ctx, nil, nil, card, 2); got != nil || !errors.Is(e, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal("unknown publication completed", got, e)
	}
	if state, e := store.Read(ctx, card, &f.state); e != nil || state == nil {
		t.Fatal(state, e)
	}
	if got, e := store.ReadIssuance(ctx); e != nil || !slices.Equal(got.Wire(), exact) {
		t.Fatal(got, e)
	}
	if x.r.publicationCounts() != partialWrites {
		t.Fatal("failed local completion wrote provider")
	}
	pub, err := x.pub.Publish(ctx, second.plan.Bundles, locs, second.budget)
	if err != nil {
		t.Fatal(err)
	}
	afterWrites := x.r.publicationCounts()
	bindings := append(slices.Clone(second.base), pub.Bindings...)
	base, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, bindings, second.budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	routes := append(slices.Clone(second.routes), nexttrust.CandidateDeltaControlBinding{Full: second.plan.Cut.Anchor, Owned: second.plan.Cut.Anchor, Retained: second.retained})
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(base, routes, len(f.retained)+len(second.retained))
	if err != nil {
		t.Fatal(err)
	}
	receipt, authority, err := nexttrust.VerifyCandidatePublishedScaleDeviceAdmission(ctx, delta, &x.f.input.Initial, f.authority, second.deviceInput, &second.plan.Cut, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	next, changed, err := nexttrust.ApplyCandidatePin(&f.state, receipt, 2)
	if err != nil || !changed {
		t.Fatal(next, changed, err)
	}
	signed, err := nexttrust.PrepareCandidateSignedLocalCheckpoint(next, receipt, authority, card, x.f.device.signer)
	if err != nil {
		t.Fatal(err)
	}
	if got, e := store.CompleteIssuance(ctx, f.receipt, f.prepared, card, 2); got != nil || !errors.Is(e, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal("wrong prior receipt consumed actual v4 pending", got, e)
	}
	out, err := store.CompleteIssuance(ctx, receipt, signed, card, 2)
	if err != nil {
		t.Fatal(err)
	}
	state, err := out.State()
	if err != nil || state != *next || state.Value.Sequence != 2 || state.LocalGeneration != 3 {
		t.Fatal(state, err)
	}
	if got, e := store.ReadIssuance(ctx); got != nil || !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(got, e)
	}
	raw, err := out.Wire()
	if err != nil {
		t.Fatal(err)
	}
	// Selected actual current material remains readable in this signed
	// local store after successful exact v4 publication and cleanup.
	m0, b0, o0 := x.r.counts()
	view, err := nexttrust.ReadCandidateSignedLocalCheckpoint(ctx, delta, &f.access, &state, raw, &x.f.creation.Version, x.f.budget.Fixture)
	if err != nil || view.Material == nil || view.Material.Digest != artifact.Digest(sha512.Sum384(x.f.data)) || view.KeyGeneration != 3 {
		t.Fatal(view, err)
	}
	m1, b1, o1 := x.r.counts()
	if x.r.publicationCounts() != afterWrites || o1 != o0 {
		t.Fatal("signed completion/read wrote provider")
	}
	t.Logf("v4 partial HEAD/POST/blobPUT/manifestPUT=%d/%d/%d/%d, exact retry=%d/%d/%d/%d, selected current read GET %d manifests/%d blobs",
		partialWrites.heads-beforeWrites.heads, partialWrites.posts-beforeWrites.posts, partialWrites.blobPuts-beforeWrites.blobPuts, partialWrites.manifestPuts-beforeWrites.manifestPuts,
		afterWrites.heads-partialWrites.heads, afterWrites.posts-partialWrites.posts, afterWrites.blobPuts-partialWrites.blobPuts, afterWrites.manifestPuts-partialWrites.manifestPuts, m1-m0, b1-b0)
}
