package nexttrust_test

import (
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"slices"
	"testing"

	enbuage "github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/fxamacker/cbor/v2"
	"github.com/opencontainers/go-digest"
)

func TestCandidateRoutedAuthorityActualFreshPostGCStore(t *testing.T) {
	t.Parallel()
	f := buildSignedLocalCheckpointFixture(t)
	x := f.x
	initial := &x.f.input.Initial
	ctx := t.Context()
	card := x.f.device.wire
	base, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, x.bindings, x.budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	priorSource, err := nexttrust.NewCandidateDeltaFixtureReader(base, []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	p0, changed, err := nexttrust.ApplyCandidatePin(nil, x.genesis, 0)
	if err != nil || !changed {
		t.Fatal(p0, changed, err)
	}
	before, err := nexttrust.PrepareCandidateRoutedAuthorityCheckpoint(ctx, p0, x.genesis, x.authority, priorSource, &f.access, card, x.f.device.signer)
	if err != nil {
		t.Fatal(err)
	}
	cm0, cb0, co0 := x.r.counts()
	cw0 := x.r.publicationCounts()
	after, err := nexttrust.PrepareCandidateRoutedAuthorityCheckpoint(ctx, &f.state, f.receipt, f.authority, f.delta, &f.access, card, x.f.device.signer)
	if err != nil {
		t.Fatal(err)
	}
	cm1, cb1, co1 := x.r.counts()
	if cm1-cm0 != 6 || cb1 != cb0 || co1 != co0 || x.r.publicationCounts() != cw0 {
		t.Fatal("route capture fetched wrong roots or wrote", cm1-cm0, cb1-cb0, co1-co0)
	}
	t.Logf("actual capture GET %d manifests/%d blobs", cm1-cm0, cb1-cb0)
	dir := t.TempDir()
	store, err := nextpinlocal.OpenEncryptedAuthorityCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Commit(ctx, x.genesis, before, card, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Commit(ctx, f.receipt, after, card, 1); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	// No old data manifests are accessible. Reopen uses a new store
	// handle and an empty transport, with no ambient candidate route map.
	f.retireOld(t)
	fresh, err := nextpinlocal.OpenEncryptedAuthorityCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fresh.Close() }()
	obs, err := fresh.Read(ctx, card, &f.state)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := obs.Wire()
	if err != nil {
		t.Fatal(err)
	}
	want, err := after.Wire()
	if err != nil || !bytes.Equal(raw, want) {
		t.Fatal(err)
	}
	transport, err := nextfixtureoci.NewLocalReadTransport(x.host, testControlRepo, testDataRepo)
	if err != nil {
		t.Fatal(err)
	}
	beforeWrites := x.r.publicationCounts()
	m0, b0, o0 := x.r.counts()
	recovered, err := nexttrust.RestoreCandidateRoutedAuthorityCheckpoint(ctx, transport, &f.access, &f.state, card, raw, x.budget.Roots, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	value, err := recovered.Authority.Value()
	if err != nil || value != f.state.Value {
		t.Fatal(value, err)
	}
	m1, b1, o1 := x.r.counts()
	if o0 != o1 || x.r.publicationCounts() != beforeWrites {
		t.Fatal("fresh routed restart wrote")
	}
	t.Logf("routed encrypted checkpoint %d bytes, local restart GET %d manifests/%d blobs", len(raw), m1-m0, b1-b0)
	// Restore validates actual retained descriptor indexes even when the
	// local signed file is intact, including current data and control.
	checkRoutedAuthorityMissing(t, f, transport, raw)
	checkRoutedAuthorityMalformedWitness(t, f, transport, raw)
	// The existing authority status and selected roster operations can
	// consume the restored receipt and exact local resolver as-is.
	status, err := nexttrust.ReadCandidateScaleAuthorityStatus(ctx, recovered.Reader, initial, recovered.Authority, x.f.budget.Fixture)
	if err != nil || status.Pin != f.state.Value || status.KeyGeneration != 2 || len(status.Live) != 1 || status.HistoryPages != 1 {
		t.Fatal(status, err)
	}
	choice, err := nexttrust.SelectCandidateExistingDevice(ctx, recovered.Reader, initial, recovered.Authority, x.input.Approval.ExpectedDevice, x.f.budget.Fixture)
	if err != nil || choice == nil {
		t.Fatal(choice, err)
	}
	if beforeWrites != x.r.publicationCounts() {
		t.Fatal("status/selection wrote")
	}
}
func checkRoutedAuthorityMissing(t *testing.T, f *signedLocalCheckpointFixture, transport nexttrust.CandidateOCITransport, raw []byte) {
	t.Helper()
	bad := slices.Clone(raw)
	bad[len(bad)-1] ^= 1
	for _, wire := range [][]byte{bad, raw[:len(raw)-1], append(slices.Clone(raw), 0)} {
		got, err := nexttrust.RestoreCandidateRoutedAuthorityCheckpoint(t.Context(), transport, &f.access, &f.state, f.x.f.device.wire, wire, f.x.budget.Roots, f.x.f.budget.Fixture)
		if got != nil || err == nil {
			t.Fatal("tampered local checkpoint", got, err)
		}
	}
	for _, b := range f.bindings {
		if b.Locator != f.first.Cut.Anchor && b.Locator != f.first.Cut.Snapshot && b.Locator != f.access.Grant {
			continue
		}
		path := "/v2/" + fixtureOCIRepository(&b.Locator) + "/manifests/sha256:" + hex.EncodeToString(b.Manifest[:])
		assertRoutedAuthorityMissing(t, f, transport, raw, path)
	}
	for _, b := range f.first.Bundles[0].Objects {
		if nextwire.ObjectID(sha512.Sum384(b)) != f.first.Cut.Anchor.Owner.Object {
			continue
		}
		assertRoutedAuthorityMissing(t, f, transport, raw, "/v2/"+testControlRepo+"/blobs/"+digest.FromBytes(b).String())
	}
}
func assertRoutedAuthorityMissing(t *testing.T, f *signedLocalCheckpointFixture, transport nexttrust.CandidateOCITransport, raw []byte, path string) {
	t.Helper()
	r := f.x.r
	r.mu.Lock()
	saved, ok := r.responses[path]
	delete(r.responses, path)
	r.mu.Unlock()
	if !ok {
		t.Fatal("missing test fixture", path)
	}
	got, err := nexttrust.RestoreCandidateRoutedAuthorityCheckpoint(t.Context(), transport, &f.access, &f.state, f.x.f.device.wire, raw, f.x.budget.Roots, f.x.f.budget.Fixture)
	r.mu.Lock()
	r.responses[path] = saved
	r.mu.Unlock()
	if got != nil || err == nil {
		t.Fatal("accepted missing exact root or object", got, err)
	}
}

func routedRaw[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var out T
	if err := artifact.DecodeBounded(raw, &out, nexttrust.CandidateLocalAuthorityMaxBytes); err != nil {
		t.Fatal(err)
	}
	return out
}
func routedEncode(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := artifact.EncodeBounded(v, nexttrust.CandidateLocalAuthorityMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func checkRoutedAuthorityMalformedWitness(t *testing.T, f *signedLocalCheckpointFixture, tr nexttrust.CandidateOCITransport, raw []byte) {
	t.Helper()
	for _, mutate := range []func([]cbor.RawMessage){
		func(routes []cbor.RawMessage) { // altered actual digest of expected Root manifest
			roots := routedRaw[[]cbor.RawMessage](t, routes[0])
			entry := routedRaw[[]cbor.RawMessage](t, roots[0])
			id := routedRaw[nexttrust.CandidateOCIManifestID](t, entry[1])
			id[0] ^= 1
			entry[1] = routedEncode(t, id)
			roots[0] = routedEncode(t, entry)
			routes[0] = routedEncode(t, roots)
		},
		func(routes []cbor.RawMessage) { // omit exact current Coverage
			roots := routedRaw[[]cbor.RawMessage](t, routes[0])
			routes[0] = routedEncode(t, roots[:len(roots)-1])
		},
		func(routes []cbor.RawMessage) { // turn prior retained owner into self/future
			entries := routedRaw[[]cbor.RawMessage](t, routes[1])
			if len(entries) == 0 {
				t.Fatal("expected actual retained routes")
			}
			entry := routedRaw[[]cbor.RawMessage](t, entries[0])
			entry[1] = routedEncode(t, uint64(1))
			entries[0] = routedEncode(t, entry)
			routes[1] = routedEncode(t, entries)
		},
		func(routes []cbor.RawMessage) { // introduce sorted, never observed object in initial owner
			entries := routedRaw[[]cbor.RawMessage](t, routes[1])
			id := nextwire.ObjectID{}
			for i := range id {
				id[i] = 255
			}
			entries = append(entries, routedEncode(t, []any{id, uint64(0)}))
			routes[1] = routedEncode(t, entries)
		},
	} {
		forged := resignRoutedWitness(t, f, raw, mutate)
		if _, err := nexttrust.VerifyCandidateRoutedAuthorityCheckpoint(forged, f.x.f.device.wire, &f.state); err != nil {
			t.Fatal("fixture must have valid outer signature", err)
		}
		got, err := nexttrust.RestoreCandidateRoutedAuthorityCheckpoint(t.Context(), tr, &f.access, &f.state, f.x.f.device.wire, forged, f.x.budget.Roots, f.x.f.budget.Fixture)
		if got != nil || err == nil {
			t.Fatal("signed/encrypted malformed route accepted", got, err)
		}
	}
}
func resignRoutedWitness(t *testing.T, f *signedLocalCheckpointFixture, raw []byte, mutate func([]cbor.RawMessage)) []byte {
	t.Helper()
	frame := routedRaw[[][]byte](t, raw)
	body := routedRaw[[]cbor.RawMessage](t, frame[0])
	ciphertext := routedRaw[[]byte](t, body[6])
	plaintext, err := enbuage.Decrypt(ciphertext, f.access.Identity)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plaintext)
	private := routedRaw[[]cbor.RawMessage](t, plaintext)
	witness := routedRaw[[]cbor.RawMessage](t, private[2])
	roots := routedRaw[[]cbor.RawMessage](t, witness[0])
	first := routedRaw[[]cbor.RawMessage](t, roots[0])
	actualManifest := routedRaw[nexttrust.CandidateOCIManifestID](t, first[1])
	if bytes.Contains(raw, actualManifest[:]) {
		t.Fatal("physical OCI manifest ID exposed in plaintext")
	}
	if bytes.Contains(raw, private[2]) {
		t.Fatal("private route witness exposed")
	}
	mutate(witness)
	private[2] = routedEncode(t, witness)
	changed := routedEncode(t, private)
	defer clear(changed)
	ciphertext, err = enbuage.EncryptForPublicKeys(changed, []string{f.x.f.device.card.Recipient})
	if err != nil {
		t.Fatal(err)
	}
	body[6] = routedEncode(t, ciphertext)
	frame[0] = routedEncode(t, body)
	frame[1], err = f.x.f.device.signer.Sign("enbu.next.local-authority-checkpoint.v2", frame[0])
	if err != nil {
		t.Fatal(err)
	}
	return routedEncode(t, frame)
}

// Two real admissions leave only permanent control and latest data
// accessible. Compare this exact workload before/after narrowing route
// retention; ordinary next authoring must still work from fresh proof.
func TestCandidateRoutedAuthorityTwoAdmissionsAndPostGCNext(t *testing.T) {
	t.Parallel()
	f := buildSignedLocalCheckpointFixture(t)
	x := f.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	card := x.f.device.wire
	dir := t.TempDir()
	previous := prepareRoutedActualStorePrior(t, f, dir)
	f.retireOld(t)
	second := buildActualScaleSecondOutbox(t, x, f.first, f.retained, f.authority, true)
	locs := []nexttrust.CandidateFixtureLocator{second.plan.Cut.Anchor, second.plan.Cut.Snapshot, second.plan.Cut.Coverage}
	pub, err := x.pub.Publish(ctx, second.plan.Bundles, locs, second.budget)
	if err != nil {
		t.Fatal(err)
	}
	bindings := append(slices.Clone(second.base), pub.Bindings...)
	routes := append(slices.Clone(second.routes), nexttrust.CandidateDeltaControlBinding{Full: second.plan.Cut.Anchor, Owned: second.plan.Cut.Anchor, Retained: second.retained})
	base, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, bindings, second.budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(base, routes, len(f.retained)+len(second.retained))
	if err != nil {
		t.Fatal(err)
	}
	pin, authority, err := nexttrust.VerifyCandidatePublishedScaleDeviceAdmission(ctx, delta, initial, f.authority, second.deviceInput, &second.plan.Cut, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	state, changed, err := nexttrust.ApplyCandidatePin(&f.state, pin, 2)
	if err != nil || !changed {
		t.Fatal(state, changed, err)
	}
	after, err := nexttrust.PrepareCandidateRoutedAuthorityCheckpoint(ctx, state, pin, authority, delta, &f.access, card, x.f.device.signer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = previous.Commit(ctx, pin, after, card, 2); err != nil {
		t.Fatal(err)
	}
	if err = previous.Close(); err != nil {
		t.Fatal(err)
	}
	removeRoutedOldData(t, f, bindings, f.first.Cut, second.deviceInput.Admission.Approval.Join)
	fresh, err := nextpinlocal.OpenEncryptedAuthorityCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fresh.Close() }()
	obs, err := fresh.Read(ctx, card, state)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := obs.Wire()
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nextfixtureoci.NewLocalReadTransport(x.host, testControlRepo, testDataRepo)
	if err != nil {
		t.Fatal(err)
	}
	m0, b0, o0 := x.r.counts()
	writes := x.r.publicationCounts()
	rebuilt, err := nexttrust.RestoreCandidateRoutedAuthorityCheckpoint(ctx, tr, &f.access, state, card, raw, second.budget.Roots, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	m1, b1, o1 := x.r.counts()
	if o1 != o0 || x.r.publicationCounts() != writes {
		t.Fatal("fresh authority reopen wrote")
	}
	t.Logf("two-admission checkpoint %d bytes, restore GET %d/%d; historical retained hints %d, current %d", len(raw), m1-m0, b1-b0, len(f.retained), len(second.retained))
	checkRoutedNextAdmission(t, f, rebuilt, initial, state)
}
func prepareRoutedActualStorePrior(t *testing.T, f *signedLocalCheckpointFixture, dir string) *nextpinlocal.EncryptedAuthorityCheckpointStore {
	t.Helper()
	x := f.x
	ctx := t.Context()
	card := x.f.device.wire
	// First and genesis credentials still exist as verified in-process
	// evidence, but this helper is called before old data retirement.
	p0, changed, err := nexttrust.ApplyCandidatePin(nil, x.genesis, 0)
	if err != nil || !changed {
		t.Fatal(p0, changed, err)
	}
	before, err := nexttrust.PrepareCandidateRoutedAuthorityCheckpoint(ctx, p0, x.genesis, x.authority, x.prior, &f.access, card, x.f.device.signer)
	if err != nil {
		t.Fatal(err)
	}
	after, err := nexttrust.PrepareCandidateRoutedAuthorityCheckpoint(ctx, &f.state, f.receipt, f.authority, f.delta, &f.access, card, x.f.device.signer)
	if err != nil {
		t.Fatal(err)
	}
	s, err := nextpinlocal.OpenEncryptedAuthorityCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Commit(ctx, x.genesis, before, card, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Commit(ctx, f.receipt, after, card, 1); err != nil {
		t.Fatal(err)
	}
	return s
}
func removeRoutedOldData(t *testing.T, f *signedLocalCheckpointFixture, bindings []nexttrust.CandidateOCIRootBinding, cut nexttrust.CandidateFixtureCut, join nexttrust.CandidateFixtureLocator) {
	t.Helper()
	r := f.x.r
	removed := 0
	r.mu.Lock()
	for _, b := range bindings {
		if b.Locator != cut.Snapshot && b.Locator != cut.Coverage && b.Locator != join {
			continue
		}
		path := "/v2/" + fixtureOCIRepository(&b.Locator) + "/manifests/sha256:" + hex.EncodeToString(b.Manifest[:])
		if _, ok := r.responses[path]; ok {
			delete(r.responses, path)
			removed++
		}
	}
	r.mu.Unlock()
	if removed != 3 {
		t.Fatal("expected actual predecessor data+Join retirement", removed)
	}
}
func checkRoutedNextAdmission(t *testing.T, f *signedLocalCheckpointFixture, rebuilt *nexttrust.CandidateRoutedAuthorityReopen, initial *nexttrust.CandidateFixtureInput, state *nexttrust.CandidatePinState) {
	t.Helper()
	x := f.x
	ctx := t.Context()
	status, err := nexttrust.ReadCandidateScaleAuthorityStatus(ctx, rebuilt.Reader, initial, rebuilt.Authority, x.f.budget.Fixture)
	if err != nil || status.Pin != state.Value || status.KeyGeneration != 3 || len(status.Live) != 1 || status.HistoryPages != 1 {
		t.Fatal(status, err)
	}
	// Read the same actual existing member's current state/rights,
	// then introduce a fresh explicit known Join root. No prior map.
	selected, err := nexttrust.SelectCandidateExistingDevice(ctx, rebuilt.Reader, initial, rebuilt.Authority, x.input.Approval.ExpectedDevice, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	device, pair := fixtureDeviceSeed(t, 213)
	join, err := nextrepo.PrepareCandidateJoinRequest(ctx, &nexttrust.CandidateJoinAuthority{Genesis: initial.Genesis, Grant: initial.Grant.Owner, RootWire: x.f.bundles[0].Objects[0], GrantWire: x.f.bundles[1].Objects[0], AuthorityCard: x.f.device.wire}, device.signer, pair.PublicKey, "third routed device", x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x.pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{join.Bundle}, []nexttrust.CandidateFixtureLocator{join.Locator}, x.budget)
	if err != nil {
		t.Fatal(err)
	}
	source, err := nexttrust.CandidateAttachRoutedJoinForTest(rebuilt, pub.Bindings[0])
	if err != nil {
		t.Fatal(err)
	}
	req := &nexttrust.CandidateScaleDeviceAdmissionInput{Existing: *selected, Admission: nexttrust.CandidateScaleAdmissionInput{Approval: nexttrust.CandidateReaderApproval{Join: join.Locator, ExpectedDevice: join.Device, ExpectedNonce: join.Nonce, Name: "third routed device"}, Slot: x.input.Slot, Person: x.input.Person}}
	writes := x.r.publicationCounts()
	plan, err := nextrepo.PrepareCandidateScaleDeviceAdmission(ctx, source, initial, rebuilt.Authority, req, x.f.device.signer, x.f.budget)
	if err != nil || plan == nil || x.r.publicationCounts() != writes {
		t.Fatal("fresh routed next authoring", err)
	}
	retained, err := nexttrust.DeriveCandidateScaleDevicePlanRoutes(ctx, source, rebuilt.Authority, plan, 8192)
	if err != nil {
		t.Fatal(err)
	}
	locs := []nexttrust.CandidateFixtureLocator{plan.Cut.Anchor, plan.Cut.Snapshot, plan.Cut.Coverage}
	published, err := x.pub.Publish(ctx, plan.Bundles, locs, x.budget)
	if err != nil {
		t.Fatal(err)
	}
	next, err := nexttrust.CandidateAttachRoutedCutForTest(rebuilt, source, &plan.Cut, published.Bindings, retained)
	if err != nil {
		t.Fatal(err)
	}
	pin, authority, err := nexttrust.VerifyCandidatePublishedScaleDeviceAdmission(ctx, next, initial, rebuilt.Authority, req, &plan.Cut, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	value, err := pin.Value()
	if err != nil || value.Sequence != 3 {
		t.Fatal(value, err)
	}
	current, err := nexttrust.ReadCandidateScaleAuthorityStatus(ctx, next, initial, authority, x.f.budget.Fixture)
	if err != nil || current.Pin != value || current.KeyGeneration != 4 || len(current.Live) != 1 || current.Live[0] != status.Live[0] || current.HistoryPages != 1 {
		t.Fatal(current, err)
	}

}
