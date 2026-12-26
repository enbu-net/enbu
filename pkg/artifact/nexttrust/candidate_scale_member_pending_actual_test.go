//go:build fixture

package nexttrust_test

import (
	"bytes"
	"crypto/sha512"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/fxamacker/cbor/v2"
)

const memberPendingCrashMode = "ENBU_NEXT_MEMBER_PENDING_TEST_CRASH"
const memberPendingCrashDir = "ENBU_NEXT_MEMBER_PENDING_TEST_DIR"
const memberPendingCrashBytes = "ENBU_NEXT_MEMBER_PENDING_TEST_WIRE"

// Parent prepares real independently authenticated synthetic signed
// bytes. The child runs the actual rooted stage/remove mechanics with
// those fixture bytes, not independent remote authorization. OS
// process death releases the lock; power-loss durability not asserted.
func TestCandidateMemberPendingCrashHelper(t *testing.T) {
	t.Parallel()
	mode := os.Getenv(memberPendingCrashMode)
	if mode == "" {
		return
	}
	dir, path := os.Getenv(memberPendingCrashDir), os.Getenv(memberPendingCrashBytes)
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	s, e := nextmemberlocal.Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	die := func() error { os.Exit(73); return nil }
	switch mode {
	case "stage-before":
		e = s.StageSignedBytesCrashFixture(t.Context(), raw, die, nil)
	case "stage-after":
		e = s.StageSignedBytesCrashFixture(t.Context(), raw, nil, die)
	case "remove-before":
		e = s.CompleteSignedBytesCrashFixture(t.Context(), raw, die, nil)
	case "remove-after":
		e = s.CompleteSignedBytesCrashFixture(t.Context(), raw, nil, die)
	default:
		t.Fatal("unknown crash mode")
	}
	t.Fatal("expected actual child death", e)
}
func runMemberPendingCrash(t *testing.T, mode, dir, rawFile string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCandidateMemberPendingCrashHelper$", "-test.count=1")
	cmd.Env = append(os.Environ(), memberPendingCrashMode+"="+mode, memberPendingCrashDir+"="+dir, memberPendingCrashBytes+"="+rawFile)
	out, e := cmd.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(e, &exited) || exited.ExitCode() != 73 {
		t.Fatal(mode, e, string(out))
	}
}
func independentMemberPendingTranscript(raw []byte) []byte {
	digest := sha512.Sum384(raw)
	// Canonical CBOR array [1, byte-string 48]. No implementation
	// encoder or private transcript helper reused.
	return append([]byte{0x82, 0x01, 0x58, 0x30}, digest[:]...)
}

func TestCandidateSignedMemberPendingActualRestart(t *testing.T) {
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
	beforePromotion := scaleMemberWriterAccess(t, st, writer, pair)
	chosen, e := nexttrust.SelectCandidateExistingDevice(ctx, st.delta(t, x.host), initial, st.prior, writer.id, b.Fixture)
	if e != nil || chosen == nil {
		t.Fatal(e)
	}
	promote := &nexttrust.CandidateScaleWriterPromotionInput{Expected: beforePromotion.Expected, Target: *chosen}
	promotion, e := nextrepo.PrepareCandidateScaleWriterPromotion(ctx, st.delta(t, x.host), initial, st.prior, promote, x.f.device.signer, x.f.budget)
	if e != nil || promotion == nil {
		t.Fatal(e)
	}
	r, retained := ordinaryPlanReader(t, st, promotion, len(promotion.Bundles))
	auth, e := nexttrust.VerifyCandidatePublishedScaleWriterPromotion(ctx, r, initial, st.prior, promote, &promotion.Cut, b.Fixture)
	if e != nil || auth == nil {
		t.Fatal(e)
	}
	st.prior = auth
	st.appendCut(t, promotion, retained)
	pinBefore, e := st.store.Read(ctx)
	if e != nil || pinBefore == nil {
		t.Fatal(e)
	}
	in := scaleMemberWriterAccess(t, st, writer, pair)
	// Two actually own-signed visible current roots, supplied in
	// intentionally reverse digest order to exercise canonical set
	// binding (not a default empty selected set).
	in.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("original X", []byte("X"), false)}
	xPlan, e := nextrepo.PrepareCandidateScaleMemberCommit(ctx, st.delta(t, x.host), in, writer.signer, b)
	if e != nil || xPlan == nil {
		t.Fatal(e)
	}
	in.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("original Y", []byte("Y"), false)}
	yPlan, e := nextrepo.PrepareCandidateScaleMemberCommit(ctx, st.delta(t, x.host), in, writer.signer, b)
	if e != nil || yPlan == nil {
		t.Fatal(e)
	}
	ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{xPlan.Bundle, yPlan.Bundle}, []nexttrust.CandidateFixtureLocator{xPlan.Locator, yPlan.Locator})
	in.Selected = []nexttrust.CandidateFixtureLocator{xPlan.Locator, yPlan.Locator}
	if bytes.Compare(in.Selected[0].Owner.Statement[:], in.Selected[1].Owner.Statement[:]) < 0 {
		in.Selected[0], in.Selected[1] = in.Selected[1], in.Selected[0]
	}
	in.Edits = []nexttrust.CandidateMemberEdit{
		memberWriterReplace(xPlan.Versions[0], "replace X", []byte("new X"), false),
		memberWriterCreate("synthetic hidden pending name", bytes.Repeat([]byte("secret synthetic bytes"), 457), true),
	}
	a := &nexttrust.CandidateScaleMemberPublicationAccess{Genesis: in.Genesis, Root: in.Root, Grant: in.Grant, Witness: in.Witness, Expected: in.Expected, Device: in.Device, Identity: in.Identity}
	ws := &memberWriterCountingSigner{Signer: writer.signer}
	writes := x.r.publicationCounts()
	prepared, e := nexttrust.PrepareCandidateScaleMemberPublication(ctx, st.delta(t, x.host), in, ws, b)
	if e != nil || prepared == nil || ws.calls != 1 {
		t.Fatal(e)
	}
	const limit = 16 << 20
	p, e := nexttrust.SignCandidateMemberPending(ctx, st.delta(t, x.host), a, prepared, ws, b, limit)
	if e != nil || p == nil || ws.calls != 2 || writes != x.r.publicationCounts() {
		t.Fatal("sign local member pending", e)
	}
	raw, e := p.Wire()
	if e != nil || bytes.Contains(raw, []byte("synthetic hidden pending name")) || bytes.Contains(raw, []byte("secret synthetic bytes")) {
		t.Fatal("plaintext pending", e)
	}
	versions, e := prepared.Versions()
	if e != nil || len(versions) != 2 || bytes.Contains(raw, versions[0].Artifact[:]) || bytes.Contains(raw, versions[1].Artifact[:]) {
		t.Fatal("clear artifact ID in pending", e)
	}
	var f [][]byte
	if e = cbor.Unmarshal(raw, &f); e != nil || len(f) != 2 {
		t.Fatal("independent frame", e)
	}
	transcript := independentMemberPendingTranscript(f[0])
	if e = signing.Verify(ws.Public(), "enbu.next.local-member-pending.v1", transcript, f[1]); e != nil {
		t.Fatal("independent transcript", e)
	}
	if e = signing.Verify(ws.Public(), "enbu.next.local-checkpoint.v1", transcript, f[1]); e == nil {
		t.Fatal("cross domain accepted")
	}

	dir := t.TempDir()
	rawFile := filepath.Join(t.TempDir(), "signed-synthetic-candidate.cbor")
	if e = os.WriteFile(rawFile, raw, 0o600); e != nil {
		t.Fatal(e)
	}
	open := func() *nextmemberlocal.Store {
		t.Helper()
		s, e := nextmemberlocal.Open(dir)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	runMemberPendingCrash(t, "stage-before", dir, rawFile)
	s := open()
	if _, e = s.Read(ctx); !errors.Is(e, nextmemberlocal.ErrNoMemberPending) {
		t.Fatal("before stage death", e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	runMemberPendingCrash(t, "stage-after", dir, rawFile)
	s = open()
	defer func() { _ = s.Close() }()
	loaded, e := s.Read(ctx)
	if e != nil || !bytes.Equal(raw, loaded) {
		t.Fatal("after stage death", e)
	}
	if e = s.Stage(ctx, p); e != nil {
		t.Fatal("identical pending", e)
	}
	reject := func(try []byte, access *nexttrust.CandidateScaleMemberPublicationAccess) {
		t.Helper()
		before := x.r.publicationCounts()
		count := ws.calls
		got, e := nexttrust.RecoverCandidateMemberPending(ctx, st.delta(t, x.host), access, try, b, limit)
		if got != nil || e == nil || ws.calls != count || before != x.r.publicationCounts() {
			t.Fatal("invalid signed pending accepted", e)
		}
		gotRaw, e := s.Read(ctx)
		if e != nil || !bytes.Equal(gotRaw, raw) {
			t.Fatal("pending overwritten")
		}
	}
	bad := bytes.Clone(raw)
	bad[len(bad)-1] ^= 1
	reject(bad, a)
	bad = append(bytes.Clone(raw), 0)
	reject(bad, a)
	wrong := *a
	wrong.Witness = beforePromotion.Witness
	wrong.Expected = beforePromotion.Expected
	reject(raw, &wrong)
	wrong = *a
	wrong.Grant.Manifest[0] ^= 1
	reject(raw, &wrong)
	// Correctly signed local body with differently bound actual Grant
	// locator must not match the original accepted physical context.
	var parts []cbor.RawMessage
	if e = cbor.Unmarshal(f[0], &parts); e != nil || len(parts) < 12 {
		t.Fatal("local body shape", e)
	}
	var selectedRows []cbor.RawMessage
	if e = cbor.Unmarshal(parts[9], &selectedRows); e != nil || len(selectedRows) != 2 {
		t.Fatal("selected shape", e)
	}
	var observedRow, otherRow cbor.RawMessage
	var previous nextwire.StatementID
	for i, row := range selectedRows {
		var tuple []cbor.RawMessage
		if e = cbor.Unmarshal(row, &tuple); e != nil || len(tuple) != 5 {
			t.Fatal("typed locator shape", e)
		}
		var owner nextwire.RecordRef
		if e = cbor.Unmarshal(tuple[2], &owner); e != nil || i > 0 && bytes.Compare(previous[:], owner.Statement[:]) >= 0 {
			t.Fatal("noncanonical selected order", e)
		}
		previous = owner.Statement
		switch owner {
		case xPlan.Locator.Owner:
			observedRow = row
		case yPlan.Locator.Owner:
			otherRow = row
		}
	}
	if len(observedRow) == 0 || len(otherRow) == 0 {
		t.Fatal("missing original exact selected root")
	}
	enc, e := cbor.CoreDetEncOptions().EncMode()
	if e != nil {
		t.Fatal(e)
	}
	// Correctly sign a distinct local frame omitting the observed base
	// source. Even a valid own local signature cannot fabricate that
	// missing selected version from globally available bytes.
	omit := slices.Clone(parts)
	omit[9], e = enc.Marshal([]cbor.RawMessage{otherRow})
	if e != nil {
		t.Fatal(e)
	}
	missingSource, e := enc.Marshal(omit)
	if e != nil {
		t.Fatal(e)
	}
	missingSig, e := writer.signer.Sign("enbu.next.local-member-pending.v1", independentMemberPendingTranscript(missingSource))
	if e != nil {
		t.Fatal(e)
	}
	missingWire, e := enc.Marshal([][]byte{missingSource, missingSig})
	if e != nil {
		t.Fatal(e)
	}
	reject(missingWire, a)
	g := a.Grant
	g.Manifest[0] ^= 1
	parts[5], e = enc.Marshal([]any{g.Placement, g.Role, g.Owner, g.Root, g.Manifest})
	if e != nil {
		t.Fatal(e)
	}
	changed, e := enc.Marshal(parts)
	if e != nil {
		t.Fatal(e)
	}
	sig, e := writer.signer.Sign("enbu.next.local-member-pending.v1", independentMemberPendingTranscript(changed))
	if e != nil {
		t.Fatal(e)
	}
	bad, e = enc.Marshal([][]byte{changed, sig})
	if e != nil {
		t.Fatal(e)
	}
	reject(bad, a)
	if e = s.Complete(ctx, &nexttrust.VerifiedMemberPendingCompletion{}); !errors.Is(e, nextmemberlocal.ErrMemberPendingConflict) {
		t.Fatal("forged cleanup", e)
	}
	in2 := *in
	in2.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("another signed pending", []byte("different"), false)}
	prepared2, e := nexttrust.PrepareCandidateScaleMemberPublication(ctx, st.delta(t, x.host), &in2, ws, b)
	if e != nil {
		t.Fatal(e)
	}
	p2, e := nexttrust.SignCandidateMemberPending(ctx, st.delta(t, x.host), a, prepared2, ws, b, limit)
	if e != nil || p2 == nil || ws.calls != 4 {
		t.Fatal(e)
	}
	if e = s.Stage(ctx, p2); !errors.Is(e, nextmemberlocal.ErrMemberPendingConflict) {
		t.Fatal("different pending staged", e)
	}
	// Fresh read/actual recovery verifies same local signature and
	// exact encrypted whole intent; no re-signing or private signer.
	recovered, e := nexttrust.RecoverCandidateMemberPending(ctx, st.delta(t, x.host), a, loaded, b, limit)
	if e != nil || recovered == nil || ws.calls != 4 || writes != x.r.publicationCounts() {
		t.Fatal("fresh recovery", e)
	}
	plan, e := recovered.Prepared()
	if e != nil {
		t.Fatal(e)
	}
	rebuilt, e := plan.Versions()
	if e != nil || !slices.Equal(rebuilt, versions) {
		t.Fatal("rebuilt encrypted edit identity", e)
	}
	bundle, loc, e := plan.PublicationBundle()
	if e != nil {
		t.Fatal(e)
	}
	root, e := nexttrust.EncodeCandidateOCIFixtureRoot(&bundle, &loc, st.budget.Roots)
	if e != nil {
		t.Fatal(e)
	}
	pub, e := nextfixtureoci.NewLocalScaleMemberPublisher(x.host, testControlRepo, testDataRepo, *st.budget)
	if e != nil {
		t.Fatal(e)
	}
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	out, e := pub.Publish(ctx, a, plan, st.bindings, st.routes, st.routeCount(), b)
	if !errors.Is(e, nextfixtureoci.ErrLocalMemberPublicationUnknown) || out == nil {
		t.Fatal("unknown", e)
	}
	gotRaw, e := s.Read(ctx)
	if e != nil || !bytes.Equal(gotRaw, raw) {
		t.Fatal("unknown lost pending", e)
	}
	if e = s.Complete(ctx, nil); !errors.Is(e, nextmemberlocal.ErrMemberPendingConflict) {
		t.Fatal("unknown cleanup", e)
	}
	out, e = pub.Publish(ctx, a, plan, st.bindings, st.routes, st.routeCount(), b)
	if e != nil || out == nil || out.State != nextfixtureoci.LocalMemberPublished || ws.calls != 4 {
		t.Fatal("exact retry", e)
	}
	st.bindings = append(st.bindings, root.Binding)
	proof, e := nexttrust.VerifyMemberPendingCompletion(ctx, st.delta(t, x.host), a, recovered, b)
	if e != nil || proof == nil || !proof.Matches(raw) {
		t.Fatal("actual completion", e)
	}
	otherRaw, e := p2.Wire()
	if e != nil || proof.Matches(otherRaw) {
		t.Fatal("wrong exact completion")
	}
	// Actual process deaths in filesystem cleanup fixture; parent
	// established real published proof and keeps same signed bytes.
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	runMemberPendingCrash(t, "remove-before", dir, rawFile)
	s = open()
	gotRaw, e = s.Read(ctx)
	if e != nil || !bytes.Equal(gotRaw, raw) {
		t.Fatal("before remove death", e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	runMemberPendingCrash(t, "remove-after", dir, rawFile)
	s = open()
	if _, e = s.Read(ctx); !errors.Is(e, nextmemberlocal.ErrNoMemberPending) {
		t.Fatal("after remove death", e)
	}
	// Ordinary public cleanup also demands the actual proof.
	if e = s.Stage(ctx, p); e != nil {
		t.Fatal(e)
	}
	freshProof, e := nexttrust.VerifyMemberPendingCompletion(ctx, st.delta(t, x.host), a, recovered, b)
	if e != nil || freshProof == nil {
		t.Fatal("fresh completion", e)
	}
	if e = s.Complete(ctx, freshProof); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Read(ctx); !errors.Is(e, nextmemberlocal.ErrNoMemberPending) {
		t.Fatal("normal complete", e)
	}
	after, e := st.store.Read(ctx)
	if e != nil || after.Value != pinBefore.Value || after.LocalGeneration != pinBefore.LocalGeneration {
		t.Fatal("authority pin mutated")
	}
	if _, e = st.store.ReadIssuance(ctx); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(e)
	}
	t.Logf("actual signed ciphertext member pending bytes%d, initial own signer2, retry zero signer; four real process-death filesystem boundaries", len(raw))
}

// Both existing composite signer suites use the same canonical local
// transcript and reject domain/byte changes. The actual restart above
// separately uses a real admitted software member and its own key.
func TestCandidateMemberPendingTranscriptBothExistingSuites(t *testing.T) {
	t.Parallel()
	raw := []byte("independent synthetic canonical body bytes")
	transcript := independentMemberPendingTranscript(raw)
	for _, device := range []testDevice{devices(t, 1)[0], p256Device(t)} {
		sig, e := device.signer.Sign("enbu.next.local-member-pending.v1", transcript)
		if e != nil {
			t.Fatal(e)
		}
		if e = signing.Verify(device.signer.Public(), "enbu.next.local-member-pending.v1", transcript, sig); e != nil {
			t.Fatal(e)
		}
		altered := bytes.Clone(transcript)
		altered[len(altered)-1] ^= 1
		if e = signing.Verify(device.signer.Public(), "enbu.next.local-member-pending.v1", altered, sig); e == nil {
			t.Fatal("altered body digest accepted")
		}
		if e = signing.Verify(device.signer.Public(), "enbu.next.local-checkpoint.v1", transcript, sig); e == nil {
			t.Fatal("wrong local domain accepted")
		}
	}
}
