package nexttrust_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/fxamacker/cbor/v2"
)

type localAuthorityPublishedContext struct {
	delta    *nexttrust.CandidateDeltaFixtureReader
	bindings []nexttrust.CandidateOCIRootBinding
	routes   []nexttrust.CandidateDeltaControlBinding
	budget   nextfixtureoci.LocalFixturePublicationBudget
}

func publishLocalAuthorityTransition(t *testing.T, x *actualScaleOutboxFixture, old *localAuthorityPublishedContext, prior *nexttrust.CandidateScaleAuthorityReceipt, plan *nexttrust.CandidateCutPlan) *localAuthorityPublishedContext {
	t.Helper()
	retained, err := nexttrust.DeriveCandidateScaleDevicePlanRoutes(t.Context(), old.delta, prior, plan, 4096)
	if err != nil {
		t.Fatal(err)
	}
	locs := []nexttrust.CandidateFixtureLocator{plan.Cut.Anchor, plan.Cut.Snapshot, plan.Cut.Coverage}
	budget := old.budget
	budget.Roots.MaxRoots = len(old.bindings) + 6
	pub, err := x.pub.Publish(t.Context(), plan.Bundles, locs, &budget)
	if err != nil {
		t.Fatal(err)
	}
	bindings := append(slices.Clone(old.bindings), pub.Bindings...)
	routes := append(slices.Clone(old.routes), nexttrust.CandidateDeltaControlBinding{Full: plan.Cut.Anchor, Owned: plan.Cut.Anchor, Retained: retained})
	return makeLocalAuthorityPublishedContext(t, x, bindings, routes, budget)
}
func makeLocalAuthorityPublishedContext(t *testing.T, x *actualScaleOutboxFixture, bindings []nexttrust.CandidateOCIRootBinding, routes []nexttrust.CandidateDeltaControlBinding, budget nextfixtureoci.LocalFixturePublicationBudget) *localAuthorityPublishedContext {
	t.Helper()
	base, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, bindings, budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range routes {
		n += len(r.Retained)
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(base, routes, n)
	if err != nil {
		t.Fatal(err)
	}
	return &localAuthorityPublishedContext{delta: delta, bindings: bindings, routes: routes, budget: budget}
}
func removeLocalAuthorityDataRoots(t *testing.T, x *actualScaleOutboxFixture, bindings []nexttrust.CandidateOCIRootBinding, cut *nexttrust.CandidateFixtureCut) {
	t.Helper()
	n := 0
	x.r.mu.Lock()
	for _, o := range bindings {
		loc := o.Locator
		if loc != cut.Snapshot && loc != cut.Coverage {
			continue
		}
		path := "/v2/" + fixtureOCIRepository(&loc) + "/manifests/sha256:" + hex.EncodeToString(o.Manifest[:])
		if _, ok := x.r.responses[path]; ok {
			delete(x.r.responses, path)
			n++
		}
	}
	x.r.mu.Unlock()
	if n != 2 {
		t.Fatal("expected exactly two old data manifests", n)
	}
}
func encodeLocalAuthorityTransition(t *testing.T, x *actualScaleOutboxFixture, prior *nexttrust.CandidatePinState, receipt *nexttrust.CandidatePinReceipt, authority *nexttrust.CandidateScaleAuthorityReceipt) (*nexttrust.CandidatePinState, []byte) {
	t.Helper()
	state, changed, err := nexttrust.ApplyCandidatePin(prior, receipt, prior.LocalGeneration)
	if err != nil || !changed {
		t.Fatal(state, changed, err)
	}
	out, err := nexttrust.PrepareCandidateEncryptedAuthorityCheckpoint(state, receipt, authority, x.f.device.wire, x.f.device.signer)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := out.Wire()
	if err != nil {
		t.Fatal(err)
	}
	return state, wire
}
func restoreLocalAuthorityTransition(t *testing.T, f *signedLocalCheckpointFixture, current *localAuthorityPublishedContext, state *nexttrust.CandidatePinState, wire []byte) *nexttrust.CandidateScaleAuthorityReceipt {
	t.Helper()
	x := f.x
	m0, b0, o0 := x.r.counts()
	before := x.r.publicationCounts()
	r, err := nexttrust.RestoreCandidateEncryptedAuthorityCheckpoint(t.Context(), current.delta, &f.access, state, wire, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	m1, b1, o1 := x.r.counts()
	if x.r.publicationCounts() != before || o0 != o1 {
		t.Fatal("authority restore wrote")
	}
	t.Logf("post-GC encrypted authority restore seq%d/gen%d: %d bytes, GET %d manifests/%d blobs", state.Value.Sequence, state.LocalGeneration, len(wire), m1-m0, b1-b0)
	return r
}

func TestCandidateLocalAuthorityActualRemovalPendingAndRekeyRecovery(t *testing.T) {
	t.Parallel()
	f := buildSignedLocalCheckpointFixture(t)
	x := f.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	old := &localAuthorityPublishedContext{delta: f.delta, bindings: f.bindings, routes: []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}, {Full: f.first.Cut.Anchor, Owned: f.first.Cut.Anchor, Retained: f.retained}}, budget: *x.budget}
	selected, err := nexttrust.SelectCandidateExistingDevice(ctx, f.delta, initial, f.authority, x.input.Approval.ExpectedDevice, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	req := &nexttrust.CandidateLocalAuthorityRemovalForTest{Device: selected.Device, Approval: selected.Approval}
	removal, err := nexttrust.CandidatePrepareLocalAuthorityRemovalForTest(ctx, old.delta, initial, f.authority, req, x.f.device.signer, x.f.budget)
	if err != nil {
		t.Fatal(err)
	}
	removed := publishLocalAuthorityTransition(t, x, old, f.authority, removal)
	receipt, authority, err := nexttrust.CandidateVerifyLocalAuthorityRemovalForTest(ctx, removed.delta, initial, f.authority, req, &removal.Cut, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	state, wire := encodeLocalAuthorityTransition(t, x, &f.state, receipt, authority)
	if state.Value.Sequence != 2 || state.LocalGeneration != 3 {
		t.Fatal(state)
	}
	// Keep the exact answered Join only as test fixture evidence for a
	// later stale replay; actual root is unavailable during restore.
	joinPath := ""
	for _, o := range x.bindings {
		if o.Locator == x.input.Approval.Join {
			joinPath = "/v2/" + fixtureOCIRepository(&o.Locator) + "/manifests/sha256:" + hex.EncodeToString(o.Manifest[:])
		}
	}
	x.r.mu.Lock()
	oldJoin, ok := x.r.responses[joinPath]
	x.r.mu.Unlock()
	if !ok {
		t.Fatal("missing initial exact Join fixture")
	}
	f.retireOld(t)
	removeLocalAuthorityDataRoots(t, x, removed.bindings, &f.first.Cut)
	recovered := restoreLocalAuthorityTransition(t, f, removed, state, wire)
	if err = nexttrust.CandidateCheckLocalAuthorityRecoveredEvidenceForTest(authority, recovered, wire, selected.Device, true, false); err != nil {
		t.Fatal("withheld/rekey/retired state not preserved", err)
	}
	checkMalformedLocalAuthorityPrivateAfterRemoval(t, f, removed, state, wire)
	before := x.r.publicationCounts()
	attempt := *x.input
	attempt.Commits = nil
	if got, e := nextrepo.PrepareCandidateScaleAdmission(ctx, removed.delta, initial, recovered, &attempt, x.f.device.signer, x.f.budget); got != nil || !errors.Is(e, artifact.ErrAuthority) {
		t.Fatal("admission while rekey pending", got, e)
	}
	if x.r.publicationCounts() != before {
		t.Fatal("refused admission wrote")
	}

	// Complete an actual material rekey from the restored, explicitly
	// withheld authority state. The independent verifier also performs
	// the distinct complete roster refresh after rekey succeeds.
	rekey, err := nexttrust.CandidatePrepareLocalAuthorityRekeyForTest(ctx, removed.delta, initial, recovered, x.f.creation.Version, x.f.device.signer, x.f.budget)
	if err != nil {
		t.Fatal(err)
	}
	rekeyed := publishLocalAuthorityTransition(t, x, removed, recovered, rekey)
	rekeyReceipt, rekeyAuthority, err := nexttrust.CandidateVerifyLocalAuthorityRekeyForTest(ctx, rekeyed.delta, initial, recovered, x.f.creation.Version, &rekey.Cut, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	next, nextWire := encodeLocalAuthorityTransition(t, x, state, rekeyReceipt, rekeyAuthority)
	if next.Value.Sequence != 3 || next.LocalGeneration != 4 {
		t.Fatal(next)
	}
	removeLocalAuthorityDataRoots(t, x, rekeyed.bindings, &removal.Cut)
	ready := restoreLocalAuthorityTransition(t, f, rekeyed, next, nextWire)
	if err = nexttrust.CandidateCheckLocalAuthorityRecoveredEvidenceForTest(rekeyAuthority, ready, nextWire, selected.Device, false, true); err != nil {
		t.Fatal("completed rekey/refreshed inventory not preserved", err)
	}
	// Independent selected material identity survives actual rekey and
	// restoration. Own read format still has no authority capability.
	readOnly, err := nexttrust.PrepareCandidateSignedLocalCheckpoint(next, rekeyReceipt, rekeyAuthority, x.f.device.wire, x.f.device.signer)
	if err != nil {
		t.Fatal(err)
	}
	readWire, err := readOnly.Wire()
	if err != nil {
		t.Fatal(err)
	}
	view, err := nexttrust.ReadCandidateSignedLocalCheckpoint(ctx, rekeyed.delta, &f.access, next, readWire, &x.f.creation.Version, x.f.budget.Fixture)
	if err != nil || view.Material == nil || view.Material.Digest != nextwire.Digest(sha256.Sum256(x.f.data)) || view.Material.FetchedChunks != 2 {
		t.Fatal(view, err)
	}

	// Exact old removed-card Join replay after a completed rekey and
	// independent refresh must still fail. No claim is made about new
	// card identity/normalized-key continuity, which needs its own rule.
	x.r.mu.Lock()
	x.r.responses[joinPath] = oldJoin
	x.r.mu.Unlock()
	before = x.r.publicationCounts()
	if got, e := nextrepo.PrepareCandidateScaleAdmission(ctx, rekeyed.delta, initial, ready, &attempt, x.f.device.signer, x.f.budget); got != nil || !errors.Is(e, nexttrust.ErrHandoverUnsupported) {
		t.Fatal("retired exact card replay accepted", got, e)
	}
	if x.r.publicationCounts() != before {
		t.Fatal("retired replay wrote")
	}
	freshLocalAuthorityAdmissionAfterRefresh(t, f, rekeyed, ready)
}

func checkMalformedLocalAuthorityPrivateAfterRemoval(t *testing.T, f *signedLocalCheckpointFixture, removed *localAuthorityPublishedContext, state *nexttrust.CandidatePinState, wire []byte) {
	t.Helper()
	x := f.x
	before := x.r.publicationCounts()
	recipient := x.f.device.card.Recipient
	oldPin, err := artifact.EncodeBounded(f.state.Value, nexttrust.CandidateLocalAuthorityMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []struct {
		index int
		raw   cbor.RawMessage
	}{
		{0, cbor.RawMessage{2}},    // unsupported private version
		{1, oldPin},                // different encrypted prior pin
		{2, cbor.RawMessage{1}},    // claim ready despite pending rekey
		{3, cbor.RawMessage{0x80}}, // missing actual history
		{4, cbor.RawMessage{0x80}}, // discard retired set
		{5, cbor.RawMessage{0xf6}}, // discard pending rekey
	} {
		forged := resignLocalAuthorityPrivateForTest(t, f, wire, recipient, func(inner []cbor.RawMessage) { inner[bad.index] = bad.raw })
		if got, e := nexttrust.RestoreCandidateEncryptedAuthorityCheckpoint(t.Context(), removed.delta, &f.access, state, forged, x.f.budget.Fixture); got != nil || e == nil {
			t.Fatal("malformed signed/encrypted private authority state accepted", bad.index, got, e)
		}
	}
	_, wrongPair := fixtureDeviceSeed(t, 244)
	forged := resignLocalAuthorityPrivateForTest(t, f, wire, wrongPair.PublicKey, nil)
	if got, e := nexttrust.RestoreCandidateEncryptedAuthorityCheckpoint(t.Context(), removed.delta, &f.access, state, forged, x.f.budget.Fixture); got != nil || e == nil {
		t.Fatal("authority checkpoint encrypted to wrong recipient", got, e)
	}
	if x.r.publicationCounts() != before {
		t.Fatal("malformed authority restore wrote")
	}
}

func freshLocalAuthorityAdmissionAfterRefresh(t *testing.T, f *signedLocalCheckpointFixture, old *localAuthorityPublishedContext, ready *nexttrust.CandidateScaleAuthorityReceipt) {
	t.Helper()
	x := f.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	device, pair := fixtureDeviceSeed(t, 231)
	join, err := nextrepo.PrepareCandidateJoinRequest(ctx, &nexttrust.CandidateJoinAuthority{Genesis: initial.Genesis, Grant: initial.Grant.Owner, RootWire: x.f.bundles[0].Objects[0], GrantWire: x.f.bundles[1].Objects[0], AuthorityCard: x.f.device.wire}, device.signer, pair.PublicKey, "fresh after explicit refresh", x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	budget := old.budget
	budget.Roots.MaxRoots = len(old.bindings) + 4
	pub, err := x.pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{join.Bundle}, []nexttrust.CandidateFixtureLocator{join.Locator}, &budget)
	if err != nil {
		t.Fatal(err)
	}
	bindings := append(slices.Clone(old.bindings), pub.Bindings...)
	withJoin := makeLocalAuthorityPublishedContext(t, x, bindings, old.routes, budget)
	input := &nexttrust.CandidateScaleAdmissionInput{Approval: nexttrust.CandidateReaderApproval{Join: join.Locator, ExpectedDevice: join.Device, ExpectedNonce: join.Nonce, Name: "fresh after explicit refresh"}, Slot: 1, Person: nextwire.PersonID{231}}
	plan, err := nextrepo.PrepareCandidateScaleAdmission(ctx, withJoin.delta, initial, ready, input, x.f.device.signer, x.f.budget)
	if err != nil {
		t.Fatal(err)
	}
	current := publishLocalAuthorityTransition(t, x, withJoin, ready, plan)
	pin, authority, err := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, current.delta, initial, ready, input, &plan.Cut, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	value, err := pin.Value()
	if err != nil || value.Sequence != 4 {
		t.Fatal(value, err)
	}
	status, err := nexttrust.ReadCandidateScaleAuthorityStatus(ctx, current.delta, initial, authority, x.f.budget.Fixture)
	if err != nil || status.Pin != value || status.KeyGeneration != 4 || len(status.Live) != 1 || status.RekeyPending {
		t.Fatal(status, err)
	}
}
