package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"testing"

	enbuage "github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/fxamacker/cbor/v2"
	"github.com/opencontainers/go-digest"
)

type localAuthorityFixture struct {
	f    *signedLocalCheckpointFixture
	wire []byte
}

func buildLocalAuthorityFixture(t *testing.T) *localAuthorityFixture {
	t.Helper()
	f := buildSignedLocalCheckpointFixture(t)
	c, err := nexttrust.PrepareCandidateEncryptedAuthorityCheckpoint(&f.state, f.receipt, f.authority, f.x.f.device.wire, f.x.f.device.signer)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := c.Wire()
	if err != nil {
		t.Fatal(err)
	}
	return &localAuthorityFixture{f: f, wire: wire}
}
func (a *localAuthorityFixture) restore(t *testing.T, wire []byte, pin *nexttrust.CandidatePinState) (*nexttrust.CandidateScaleAuthorityReceipt, error) {
	t.Helper()
	return nexttrust.RestoreCandidateEncryptedAuthorityCheckpoint(t.Context(), a.f.delta, &a.f.access, pin, wire, a.f.x.f.budget.Fixture)
}
func TestCandidateLocalAuthorityActualPostGCReopenAndNextAdmission(t *testing.T) {
	t.Parallel()
	a := buildLocalAuthorityFixture(t)
	f := a.f
	x := f.x
	f.retireOld(t)
	before := x.r.publicationCounts()
	m0, b0, o0 := x.r.counts()
	recovered, err := a.restore(t, a.wire, &f.state)
	if err != nil {
		t.Fatal(err)
	}
	value, err := recovered.Value()
	if err != nil || value != f.state.Value {
		t.Fatal(value, err)
	}
	m1, b1, o1 := x.r.counts()
	if o1 != o0 || x.r.publicationCounts() != before {
		t.Fatal("authority reopen wrote")
	}
	t.Logf("encrypted authority checkpoint %d bytes, post-GC exact current complete roster/chain/history restore GET %d manifests/%d blobs", len(a.wire), m1-m0, b1-b0)

	// Author and independently verify an actual same-person second
	// admission using ONLY the restored authority proof as prior. Old
	// answered Join/covered Commit/Snapshot/Coverage remain absent.
	second := buildActualScaleSecondOutbox(t, x, f.first, f.retained, recovered, true)
	locs := []nexttrust.CandidateFixtureLocator{second.plan.Cut.Anchor, second.plan.Cut.Snapshot, second.plan.Cut.Coverage}
	pub, err := x.pub.Publish(t.Context(), second.plan.Bundles, locs, second.budget)
	if err != nil {
		t.Fatal(err)
	}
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
	pin, authority, err := nexttrust.VerifyCandidatePublishedScaleDeviceAdmission(t.Context(), delta, &x.f.input.Initial, recovered, second.deviceInput, &second.plan.Cut, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	next, err := pin.Value()
	if err != nil || next.Sequence != 2 {
		t.Fatal(next, err)
	}
	status, err := nexttrust.ReadCandidateScaleAuthorityStatus(t.Context(), delta, &x.f.input.Initial, authority, x.f.budget.Fixture)
	if err != nil || status.Pin != next || status.KeyGeneration != 3 || len(status.Live) != 1 {
		t.Fatal(status, err)
	}
}

func TestCandidateLocalAuthorityRejectsReadOnlyWrongPinIdentityAndMissingObjects(t *testing.T) {
	t.Parallel()
	a := buildLocalAuthorityFixture(t)
	f := a.f
	if got, e := a.restore(t, f.wire, &f.state); got != nil || e == nil {
		t.Fatal("own read observation promoted", got, e)
	}
	if got, e := nexttrust.VerifyCandidateSignedLocalCheckpoint(a.wire, f.x.f.device.wire, &f.state); got != nil || e == nil {
		t.Fatal("authority envelope confused with own read", got, e)
	}
	bad := slices.Clone(a.wire)
	bad[len(bad)-1] ^= 1
	for _, raw := range [][]byte{bad, a.wire[:len(a.wire)-1], append(slices.Clone(a.wire), 0), nil} {
		if got, e := a.restore(t, raw, &f.state); got != nil || e == nil {
			t.Fatal("malformed/tampered authority envelope", got, e)
		}
	}
	wrongPin := f.state
	wrongPin.LocalGeneration++
	if got, e := a.restore(t, a.wire, &wrongPin); got != nil || e == nil {
		t.Fatal("wrong expected generation", got, e)
	}
	old, changed, err := nexttrust.ApplyCandidatePin(nil, f.x.genesis, 0)
	if err != nil || !changed {
		t.Fatal(old, changed, err)
	}
	if got, e := a.restore(t, a.wire, old); got != nil || e == nil {
		t.Fatal("wrong old expected pin", got, e)
	}
	_, wrong := fixtureDeviceSeed(t, 205)
	access := f.access
	access.Identity = wrong.Identity
	if got, e := nexttrust.RestoreCandidateEncryptedAuthorityCheckpoint(t.Context(), f.delta, &access, &f.state, a.wire, f.x.f.budget.Fixture); got != nil || e == nil {
		t.Fatal("wrong actual recipient", got, e)
	}
	wrongDevice, _ := fixtureDeviceSeed(t, 206)
	if got, e := nexttrust.PrepareCandidateEncryptedAuthorityCheckpoint(&f.state, f.receipt, f.authority, wrongDevice.wire, f.x.f.device.signer); got != nil || e == nil {
		t.Fatal("wrong actual authority card", got, e)
	}
	// Even a freshly valid local authority signature cannot substitute
	// a different physical manifest for a previously accepted exact
	// permanent owner record in the provided exact local resolver.
	wrongOwner := signedLocalAuthorityOwnerSubstitutionForTest(t, a)
	if got, e := a.restore(t, wrongOwner, &f.state); got != nil || e == nil {
		t.Fatal("re-signed wrong physical owner accepted", got, e)
	}
	// Permanent administrative evidence must still be present; the
	// encrypted local state is not a substitute for actual signed records.
	ownerBlob := "/v2/" + testControlRepo + "/blobs/" + digest.FromBytes(f.x.f.bundles[2].Objects[0]).String()
	checkAuthorityMissing(t, a, ownerBlob)
	// Current Coverage remains mandatory even though the old Coverage
	// can retire. This stricter authoring state is not a read-only view.
	var covPath string
	for i := range f.first.Bundles {
		b := &f.first.Bundles[i]
		if b.Role != nexttrust.CandidateFixtureCoverageRoot {
			continue
		}
		encoded, e := nexttrust.EncodeCandidateOCIFixtureRoot(b, &f.first.Cut.Coverage, f.x.budget.Roots)
		if e != nil {
			t.Fatal(e)
		}
		covPath = "/v2/" + fixtureOCIRepository(&f.first.Cut.Coverage) + "/manifests/sha256:" + hex.EncodeToString(encoded.Binding.Manifest[:])
	}
	checkAuthorityMissing(t, a, covPath)
	historyID := independentAuthorityEnvelopeCheck(t, a)
	var historyPath string
	for _, raw := range f.first.Bundles[1].Objects {
		if nextwire.ObjectID(sha256.Sum256(raw)) == historyID {
			historyPath = "/v2/" + testDataRepo + "/blobs/" + digest.FromBytes(raw).String()
			break
		}
	}
	checkAuthorityMissing(t, a, historyPath)
	if got, e := a.restore(t, a.wire, &f.state); got == nil || e != nil {
		t.Fatal(got, e)
	}
}
func checkAuthorityMissing(t *testing.T, a *localAuthorityFixture, path string) {
	t.Helper()
	r := a.f.x.r
	r.mu.Lock()
	saved, ok := r.responses[path]
	delete(r.responses, path)
	r.mu.Unlock()
	if !ok {
		t.Fatal("expected actual object for missing history/authority case", path)
	}
	if got, e := a.restore(t, a.wire, &a.f.state); got != nil || e == nil {
		t.Fatal("required actual record absent but authority restored", got, e)
	}
	r.mu.Lock()
	r.responses[path] = saved
	r.mu.Unlock()
}

type localAuthorityTestHistory struct {
	_          struct{} `cbor:",toarray"`
	ID         nextwire.ObjectID
	Size       int
	Generation uint64
}

func independentAuthorityEnvelopeCheck(t *testing.T, a *localAuthorityFixture) nextwire.ObjectID {
	t.Helper()
	maxBytes := nexttrust.CandidateLocalAuthorityMaxBytes
	var frame [][]byte
	if err := artifact.DecodeBounded(a.wire, &frame, maxBytes); err != nil || len(frame) != 2 {
		t.Fatal(err, len(frame))
	}
	key := a.f.x.f.device.card.Key
	if err := signing.Verify(key, "enbu.next.local-authority-checkpoint.v1", frame[0], frame[1]); err != nil {
		t.Fatal(err)
	}
	if err := signing.Verify(key, "enbu.next.local-checkpoint.v1", frame[0], frame[1]); err == nil {
		t.Fatal("admin body accepted in own read domain")
	}
	var body []cbor.RawMessage
	if err := artifact.DecodeBounded(frame[0], &body, maxBytes); err != nil || len(body) != 7 {
		t.Fatal(err, len(body))
	}
	var cipher []byte
	if err := artifact.DecodeBounded(body[6], &cipher, maxBytes); err != nil {
		t.Fatal(err)
	}
	plain, err := enbuage.Decrypt(cipher, a.f.access.Identity)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	if bytes.Contains(a.wire, plain) || bytes.Contains(a.wire, []byte(a.f.x.input.Approval.Name)) {
		t.Fatal("private baseline or member name in plaintext")
	}
	var inner []cbor.RawMessage
	if err = artifact.DecodeBounded(plain, &inner, maxBytes); err != nil || len(inner) != 6 {
		t.Fatal(err, len(inner))
	}
	var history []localAuthorityTestHistory
	if err = artifact.DecodeBounded(inner[3], &history, maxBytes); err != nil || len(history) != 1 {
		t.Fatal(err, len(history))
	}
	return history[0].ID
}

// Constructs only malformed synthetic local test envelopes using the
// actual fixture authority key. Valid signatures/encryption must not
// excuse an incoherent private observation.
func resignLocalAuthorityPrivateForTest(t *testing.T, f *signedLocalCheckpointFixture, wire []byte, recipient string, mutate func([]cbor.RawMessage)) []byte {
	t.Helper()
	maxBytes := nexttrust.CandidateLocalAuthorityMaxBytes
	var frame [][]byte
	if err := artifact.DecodeBounded(wire, &frame, maxBytes); err != nil || len(frame) != 2 {
		t.Fatal(err, len(frame))
	}
	var public []cbor.RawMessage
	if err := artifact.DecodeBounded(frame[0], &public, maxBytes); err != nil || len(public) != 7 {
		t.Fatal(err, len(public))
	}
	var cipher []byte
	if err := artifact.DecodeBounded(public[6], &cipher, maxBytes); err != nil {
		t.Fatal(err)
	}
	plain, err := enbuage.Decrypt(cipher, f.access.Identity)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	var private []cbor.RawMessage
	if err = artifact.DecodeBounded(plain, &private, maxBytes); err != nil || len(private) != 6 {
		t.Fatal(err, len(private))
	}
	if mutate != nil {
		mutate(private)
	}
	changed, err := artifact.EncodeBounded(private, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(changed)
	enc, err := enbuage.EncryptForPublicKeys(changed, []string{recipient})
	if err != nil {
		t.Fatal(err)
	}
	public[6], err = artifact.EncodeBounded(enc, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	body, err := artifact.EncodeBounded(public, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := f.x.f.device.signer.Sign("enbu.next.local-authority-checkpoint.v1", body)
	if err != nil {
		t.Fatal(err)
	}
	if err = signing.Verify(f.x.f.device.card.Key, "enbu.next.local-authority-checkpoint.v1", body, sig); err != nil {
		t.Fatal(err)
	}
	out, err := artifact.EncodeBounded([][]byte{body, sig}, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func signedLocalAuthorityOwnerSubstitutionForTest(t *testing.T, a *localAuthorityFixture) []byte {
	t.Helper()
	maxBytes := nexttrust.CandidateLocalAuthorityMaxBytes
	var frame [][]byte
	if err := artifact.DecodeBounded(a.wire, &frame, maxBytes); err != nil || len(frame) != 2 {
		t.Fatal(err, len(frame))
	}
	var public []cbor.RawMessage
	if err := artifact.DecodeBounded(frame[0], &public, maxBytes); err != nil || len(public) != 7 {
		t.Fatal(err, len(public))
	}
	var owners []cbor.RawMessage
	if err := artifact.DecodeBounded(public[5], &owners, maxBytes); err != nil || len(owners) < 2 {
		t.Fatal(err, len(owners))
	}
	var entry []cbor.RawMessage
	if err := artifact.DecodeBounded(owners[0], &entry, maxBytes); err != nil || len(entry) != 2 {
		t.Fatal(err, len(entry))
	}
	var loc []cbor.RawMessage
	if err := artifact.DecodeBounded(entry[1], &loc, maxBytes); err != nil || len(loc) != 5 {
		t.Fatal(err, len(loc))
	}
	var manifest nexttrust.CandidateFixtureManifestID
	if err := artifact.DecodeBounded(loc[4], &manifest, maxBytes); err != nil {
		t.Fatal(err)
	}
	manifest[0] ^= 1
	var err error
	loc[4], err = artifact.EncodeBounded(manifest, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	entry[1], err = artifact.EncodeBounded(loc, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	owners[0], err = artifact.EncodeBounded(entry, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	public[5], err = artifact.EncodeBounded(owners, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	body, err := artifact.EncodeBounded(public, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := a.f.x.f.device.signer.Sign("enbu.next.local-authority-checkpoint.v1", body)
	if err != nil {
		t.Fatal(err)
	}
	if err = signing.Verify(a.f.x.f.device.card.Key, "enbu.next.local-authority-checkpoint.v1", body, sig); err != nil {
		t.Fatal(err)
	}
	wire, err := artifact.EncodeBounded([][]byte{body, sig}, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}
