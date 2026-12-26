//go:build fixture

package nexttrust_test

import (
	"bytes"
	"crypto/sha512"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

const streamedLocalIntentDomain = "enbu.next.local-streamed-member-intent.v1"

type independentStreamIntentLocator struct {
	_         struct{} `cbor:",toarray"`
	Placement nexttrust.CandidateFixturePlacement
	Role      nexttrust.CandidateFixtureRole
	Owner     nextwire.RecordRef
	Root      nexttrust.CandidateFixtureRootID
	Manifest  nexttrust.CandidateFixtureManifestID
}
type independentStreamIntentOwner struct {
	_        struct{} `cbor:",toarray"`
	Sequence uint64
	Location independentStreamIntentLocator
}
type independentStreamIntentContext struct {
	_                             struct{} `cbor:",toarray"`
	Position                      nexttrust.CandidatePinValue
	Device                        nextwire.DeviceID
	Mode                          nexttrust.CandidateFixturePathMode
	Root, Grant, Anchor, Snapshot independentStreamIntentLocator
	Owners                        []independentStreamIntentOwner
	Selected                      []independentStreamIntentLocator
}
type independentStreamIntentBody struct {
	_                         struct{} `cbor:",toarray"`
	Version                   uint64
	Context                   independentStreamIntentContext
	Commit                    independentStreamIntentLocator
	Physical                  nexttrust.CandidateOCIManifestID
	Record, Changes, Manifest []byte
	VersionsDigest            [48]byte
}
type independentStreamIntentFrame struct {
	_               struct{} `cbor:",toarray"`
	Body, Signature []byte
}
type independentStreamIntentTranscript struct {
	_       struct{} `cbor:",toarray"`
	Version uint64
	Digest  [48]byte
}

func independentStreamIntentSignedBytes(t *testing.T, body independentStreamIntentBody, signer signing.Signer, domain string, limit int) []byte {
	t.Helper()
	raw, e := artifact.EncodeBounded(&body, limit)
	if e != nil {
		t.Fatal(e)
	}
	transcript, e := artifact.EncodeBounded(&independentStreamIntentTranscript{Version: 1, Digest: sha512.Sum384(raw)}, 256)
	if e != nil {
		t.Fatal(e)
	}
	sig, e := signer.Sign(domain, transcript)
	if e != nil {
		t.Fatal(e)
	}
	wire, e := artifact.EncodeBounded(&independentStreamIntentFrame{Body: raw, Signature: sig}, limit)
	if e != nil {
		t.Fatal(e)
	}
	return wire
}
func independentReadStreamIntent(t *testing.T, wire []byte, p *nexttrust.CandidatePreparedStreamedEdits, in *nexttrust.CandidateScaleMemberWriterInput, signer signing.Signer, limit int) (independentStreamIntentBody, independentStreamIntentFrame) {
	t.Helper()
	var frame independentStreamIntentFrame
	var body independentStreamIntentBody
	if e := artifact.DecodeBounded(wire, &frame, limit); e != nil {
		t.Fatal(e)
	}
	if e := artifact.DecodeBounded(frame.Body, &body, limit); e != nil {
		t.Fatal(e)
	}
	transcript, e := artifact.EncodeBounded(&independentStreamIntentTranscript{Version: 1, Digest: sha512.Sum384(frame.Body)}, 256)
	if e != nil || signing.Verify(signer.Public(), streamedLocalIntentDomain, transcript, frame.Signature) != nil {
		t.Fatal("independent local signature", e)
	}
	staged := stagedStreamedInput(t, p)
	clearVersions, e := artifact.EncodeBounded(staged.Versions, 4096*80+64)
	if e != nil || body.VersionsDigest != sha512.Sum384(clearVersions) || body.Version != 1 || body.Context.Position != in.Expected || body.Context.Device != in.Device || len(body.Context.Selected) != len(in.Selected) || body.Commit.Owner != staged.Binding.Locator.Owner || body.Physical != staged.Binding.Manifest || !bytes.Equal(body.Record, staged.Record) || !bytes.Equal(body.Changes, staged.Changes) || !bytes.Equal(body.Manifest, staged.Manifest) {
		t.Fatal("independent exact local body", e)
	}
	for _, v := range staged.Versions {
		if bytes.Contains(wire, v.Artifact[:]) {
			t.Fatal("clear artifact ID in local intent")
		}
	}
	if bytes.Contains(wire, []byte("synthetic A")) || bytes.Contains(wire, []byte("synthetic B")) || bytes.Contains(wire, bytes.Repeat([]byte{0x72}, 128)) {
		t.Fatal("clear metadata or material in intent")
	}
	for i := 1; i < len(body.Context.Selected); i++ {
		if bytes.Compare(body.Context.Selected[i-1].Owner.Statement[:], body.Context.Selected[i].Owner.Statement[:]) >= 0 {
			t.Fatal("canonical selected order")
		}
	}
	return body, frame
}

func TestCandidateStreamedOwnMemberSignedLocalIntentActual(t *testing.T) {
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
	oci := nexttrust.CandidateOCIBudget{MaxRoots: 1, MaxManifestBytes: 1 << 20, MaxObjectsPerRoot: 128}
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
	ws := &memberWriterCountingSigner{Signer: writer.signer}
	rs := &memberWriterCountingSigner{Signer: reader.signer}
	in := scaleMemberWriterAccess(t, st, writer, writerPair)
	oldA, oldB := bytes.Repeat([]byte{0x11}, 8193), bytes.Repeat([]byte{0x22}, 4099)
	in.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("old synthetic A", oldA, true), memberWriterCreate("old synthetic B", oldB, true)}
	first, e := nextrepo.PrepareCandidateScaleMemberCommit(ctx, st.delta(t, x.host), in, ws, b)
	if e != nil || first == nil {
		t.Fatal(e)
	}
	ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{first.Bundle}, []nexttrust.CandidateFixtureLocator{first.Locator})
	// An independent irrelevant selected root is intentionally part of
	// original local intent: omitting it could still permit the edits,
	// but must not acquire a new signature for the original preparation.
	in.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("synthetic unrelated", []byte("unrelated"), false)}
	extra, e := nextrepo.PrepareCandidateScaleMemberCommit(ctx, st.delta(t, x.host), in, ws, b)
	if e != nil || extra == nil {
		t.Fatal(e)
	}
	ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{extra.Bundle}, []nexttrust.CandidateFixtureLocator{extra.Locator})
	in.Edits = nil
	in.Selected = []nexttrust.CandidateFixtureLocator{extra.Locator, first.Locator}
	mixed := streamedMemberMixedEdits(first.Versions[0], first.Versions[1])
	b.Fixture.Material.MaxRequests = 4
	b.Fixture.Material.MaxChunks = 5
	b.Fixture.Material.MaxFetchedBytes = uint64(len(oldA)+len(oldB)) + mixed[0].Value.Size + mixed[2].Value.Size
	spool := &streamedCreateSpool{path: t.TempDir()}
	p, e := nexttrust.PrepareCandidateScaleMemberStreamedEdits(ctx, st.delta(t, x.host), in, mixed, spool, ws, b, oci)
	if e != nil || p == nil {
		t.Fatal(e)
	}
	ro := &streamedReopenReadSpool{store: &streamedCreateSpool{path: spool.path}}
	limit := 1 << 20
	rejectSign := func(access *nexttrust.CandidateScaleMemberWriterInput, signer *memberWriterCountingSigner, maxBytes int) {
		t.Helper()
		signs, writes := signer.calls, x.r.publicationCounts()
		got, e := nexttrust.SignCandidateStreamedIntent(ctx, st.delta(t, x.host), access, p, ro, signer, b, oci, maxBytes)
		if got != nil || e == nil || signer.calls != signs || x.r.publicationCounts() != writes {
			t.Fatal("invalid intent signed", e)
		}
	}
	wrong := *in
	wrong.Selected = []nexttrust.CandidateFixtureLocator{first.Locator}
	rejectSign(&wrong, ws, limit)
	wrong = *in
	wrong.Expected.Scope[0] ^= 1
	rejectSign(&wrong, ws, limit)
	rejectSign(in, rs, limit)
	rejectSign(in, ws, 64)
	stagePath := spool.file(spool.objects[0])
	originalPack, e := os.ReadFile(stagePath)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(stagePath); e != nil {
		t.Fatal(e)
	}
	rejectSign(in, ws, limit)
	if e = os.WriteFile(stagePath, originalPack, 0o600); e != nil {
		t.Fatal(e)
	}

	// Order of the set is not semantic, original exact members are.
	canonical := *in
	canonical.Selected = slices.Clone(in.Selected)
	slices.Reverse(canonical.Selected)
	beforeSigns, beforeWrites := ws.calls, x.r.publicationCounts()
	reads := ro.store.reads
	signed, e := nexttrust.SignCandidateStreamedIntent(ctx, st.delta(t, x.host), &canonical, p, ro, ws, b, oci, limit)
	if e != nil || signed == nil || ws.calls != beforeSigns+1 || ro.store.reads-reads != 3 || ro.store.puts != 0 || x.r.publicationCounts() != beforeWrites {
		t.Fatal("actual local intent signing", e)
	}
	wire, e := signed.Wire()
	if e != nil {
		t.Fatal(e)
	}
	body, frame := independentReadStreamIntent(t, wire, p, &canonical, writer.signer, limit)
	// Additional actual authoring only to obtain a different valid stage
	// for the signed-body substitution negative.
	swapSpool := &streamedCreateSpool{path: t.TempDir()}
	swap, e := nexttrust.PrepareCandidateScaleMemberStreamedEdits(ctx, st.delta(t, x.host), in, streamedMemberMixedEdits(first.Versions[0], first.Versions[1]), swapSpool, ws, b, oci)
	if e != nil || swap == nil {
		t.Fatal(e)
	}
	swapped := stagedStreamedInput(t, swap)
	fresh := scaleMemberWriterAccess(t, st, writer, writerPair)
	signs, writes := ws.calls, x.r.publicationCounts()
	pinBefore, e := st.store.Read(ctx)
	if e != nil || pinBefore == nil {
		t.Fatal(e)
	}
	recoverReject := func(access *nexttrust.CandidateScaleMemberWriterInput, raw []byte, read *streamedReopenReadSpool) {
		t.Helper()
		got, e := nexttrust.RecoverCandidateStreamedIntent(ctx, st.delta(t, x.host), access, raw, read, b, oci, limit)
		if got != nil || e == nil || ws.calls != signs || read.store.puts != 0 || x.r.publicationCounts() != writes {
			t.Fatal("invalid intent recovered or wrote", e)
		}
	}
	wrong = *fresh
	wrong.Selected = in.Selected
	recoverReject(&wrong, wire, ro)
	wrong = *fresh
	wrong.Expected.Workspace[0] ^= 1
	recoverReject(&wrong, wire, ro)
	readerAccess := scaleMemberWriterAccess(t, st, reader, readerPair)
	recoverReject(readerAccess, wire, ro)
	bad := bytes.Clone(wire)
	bad[len(bad)-1] ^= 1
	recoverReject(fresh, bad, ro)
	if wire[0] != 0x82 {
		t.Fatal("unexpected frame encoding")
	}
	noncanonical := append([]byte{0x9f}, wire[1:]...)
	noncanonical = append(noncanonical, 0xff)
	recoverReject(fresh, noncanonical, ro)
	for _, change := range []func(*independentStreamIntentBody){
		func(v *independentStreamIntentBody) { v.Context.Selected = v.Context.Selected[:1] },
		func(v *independentStreamIntentBody) { v.VersionsDigest[0] ^= 1 },
		func(v *independentStreamIntentBody) { v.Physical[0] ^= 1 },
		func(v *independentStreamIntentBody) {
			v.Record = swapped.Record
			v.Changes = swapped.Changes
			v.Manifest = swapped.Manifest
		},
	} {
		changed := body
		changed.Context.Selected = slices.Clone(body.Context.Selected)
		change(&changed)
		raw, e := artifact.EncodeBounded(&changed, limit)
		if e != nil {
			t.Fatal(e)
		}
		f := frame
		f.Body = raw
		fake, e := artifact.EncodeBounded(&f, limit)
		if e != nil {
			t.Fatal(e)
		}
		recoverReject(fresh, fake, ro)
	}
	// In synthetic fixture independently sign a wrong version digest
	// under the actual valid key: signature alone must not grant recovery.
	badBody := body
	badBody.VersionsDigest[0] ^= 1
	recoverReject(fresh, independentStreamIntentSignedBytes(t, badBody, writer.signer, streamedLocalIntentDomain, limit), ro)
	recoverReject(fresh, independentStreamIntentSignedBytes(t, body, writer.signer, "enbu.next.local-member-pending.v1", limit), ro)
	// Correct original envelope cannot consume another valid stage's spool.
	recoverReject(fresh, wire, &streamedReopenReadSpool{store: &streamedCreateSpool{path: swapSpool.path}})
	cmp := routeComparison{s: st}
	path := fmt.Sprintf("/v2/%s/blobs/%s", testDataRepo, digest.FromBytes(first.Bundle.Objects[2]))
	cmp.withDamagedRetainedObject(t, path, false, func() { recoverReject(fresh, wire, ro) })
	file := spool.file(spool.objects[len(spool.objects)-1])
	raw, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(file); e != nil {
		t.Fatal(e)
	}
	recoverReject(fresh, wire, ro)
	if e = os.WriteFile(file, raw, 0o600); e != nil {
		t.Fatal(e)
	}
	freshRead := &streamedReopenReadSpool{store: &streamedCreateSpool{path: spool.path}}
	m0, b0, _ := x.r.counts()
	restored, e := nexttrust.RecoverCandidateStreamedIntent(ctx, st.delta(t, x.host), fresh, wire, freshRead, b, oci, limit)
	if e != nil || restored == nil || ws.calls != signs || freshRead.store.puts != 0 || freshRead.store.reads != 3 || x.r.publicationCounts() != writes {
		t.Fatal("actual signerless local intent recovery", e)
	}
	again, e := restored.Wire()
	if e != nil || !bytes.Equal(again, wire) {
		t.Fatal("exact original signed wire", e)
	}
	observation, e := restored.Reopened()
	if e != nil {
		t.Fatal(e)
	}
	v, e := observation.Versions()
	expected, _ := p.Versions()
	if e != nil || !slices.Equal(v, expected) {
		t.Fatal("exact recovered ordered version digest", e)
	}
	pinAfter, e := st.store.Read(ctx)
	if e != nil || pinAfter == nil || *pinAfter != *pinBefore {
		t.Fatal("pin changed")
	}
	m1, b1, _ := x.r.counts()
	t.Logf("actual local signed streamed intent %d bytes; fresh signerless recovery GET%d/%d and 3 independent staged reads, zero writes", len(wire), m1-m0, b1-b0)
}

// Local transcript primitive under both existing composite suites;
// this is independent signature-domain evidence, not a claim that
// the whole actual member workflow ran on both hardware algorithms.
func TestCandidateStreamedIntentTranscriptBothSuites(t *testing.T) {
	t.Parallel()
	raw := []byte{0x82, 0x01, 0x42, 0x01, 0x02}
	transcript, e := artifact.EncodeBounded(&independentStreamIntentTranscript{Version: 1, Digest: sha512.Sum384(raw)}, 256)
	if e != nil {
		t.Fatal(e)
	}
	for _, device := range []testDevice{devices(t, 1)[0], p256Device(t)} {
		sig, e := device.signer.Sign(streamedLocalIntentDomain, transcript)
		if e != nil || signing.Verify(device.signer.Public(), streamedLocalIntentDomain, transcript, sig) != nil {
			t.Fatal("local transcript", e)
		}
		altered := bytes.Clone(transcript)
		altered[len(altered)-1] ^= 1
		if signing.Verify(device.signer.Public(), streamedLocalIntentDomain, altered, sig) == nil || signing.Verify(device.signer.Public(), "enbu.next.local-member-pending.v1", transcript, sig) == nil {
			t.Fatal("altered body/domain accepted")
		}
	}
}
