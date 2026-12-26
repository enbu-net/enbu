package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func scaleWriterAdmitOwnIdentity(t *testing.T, st *publicPositionalSeries, slot uint64, marker byte) (testDevice, *age.KeyPair) {
	t.Helper()
	x := st.x
	initial := &x.f.input.Initial
	d, pair := fixtureDeviceSeed(t, marker)
	j, e := nextrepo.PrepareCandidateJoinRequest(t.Context(), &nexttrust.CandidateJoinAuthority{Genesis: initial.Genesis, Grant: initial.Grant.Owner, RootWire: x.f.bundles[0].Objects[0], GrantWire: x.f.bundles[1].Objects[0], AuthorityCard: x.f.bundles[1].Objects[1]}, d.signer, pair.PublicKey, "actual scale writer participant", x.f.budget.Fixture)
	if e != nil {
		t.Fatal(e)
	}
	ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{j.Bundle}, []nexttrust.CandidateFixtureLocator{j.Locator})
	change := *st.newJoin(t, slot)
	change.Approval = nexttrust.CandidateReaderApproval{Join: j.Locator, ExpectedDevice: j.Device, ExpectedNonce: j.Nonce, Name: "actual scale writer participant"}
	change.Person = nextwire.PersonID{marker}
	st.step(t, &change)
	return d, pair
}

func scaleMemberWriterAccess(t *testing.T, st *publicPositionalSeries, d testDevice, pair *age.KeyPair) *nexttrust.CandidateScaleMemberWriterInput {
	t.Helper()
	w, e := nexttrust.NewCandidateScaleMemberWriterWitness(st.prior)
	if e != nil || w == nil {
		t.Fatal(e)
	}
	p, e := st.prior.Value()
	if e != nil {
		t.Fatal(e)
	}
	initial := &st.x.f.input.Initial
	return &nexttrust.CandidateScaleMemberWriterInput{Genesis: initial.Genesis, Root: initial.Root, Grant: initial.Grant, Witness: w, Expected: p, Device: d.id, Identity: pair.Identity}
}

func TestCandidateScalePromotedActualMemberEditsThenAuthorityCut(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeriesMode(t, true)
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	reader, readerPair := scaleWriterAdmitOwnIdentity(t, st, 1, 203)
	writer, writerPair := scaleWriterAdmitOwnIdentity(t, st, 2, 204)
	x.f.budget.MaxChunks = 4
	x.f.budget.Fixture.Material.MaxRequests = 4
	x.f.budget.Fixture.Material.MaxChunks = 8
	b := nexttrust.CandidateCreationBudget(x.f.budget)
	ws := &memberWriterCountingSigner{Signer: writer.signer}
	rs := &memberWriterCountingSigner{Signer: reader.signer}
	reject := func(in *nexttrust.CandidateScaleMemberWriterInput, s *memberWriterCountingSigner, budget nexttrust.CandidateCreationBudget, want error) {
		t.Helper()
		writes := x.r.publicationCounts()
		signs := s.calls
		out, e := nextrepo.PrepareCandidateScaleMemberCommit(ctx, st.delta(t, x.host), in, s, budget)
		if out != nil || e == nil || (want != nil && !errors.Is(e, want)) || writes != x.r.publicationCounts() || signs != s.calls {
			t.Fatal("invalid scale writer accepted or signed/wrote", e)
		}
	}
	before := scaleMemberWriterAccess(t, st, writer, writerPair)
	before.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("reader denied", []byte("synthetic"), false)}
	reject(before, ws, b, artifact.ErrAuthority)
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

	in := scaleMemberWriterAccess(t, st, writer, writerPair)
	dataB := bytes.Repeat([]byte{0x53}, 8193)
	in.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("scale B", dataB, true), memberWriterCreate("scale C", []byte("C"), false)}
	wrong := *in
	wrong.Witness = before.Witness
	reject(&wrong, ws, b, nexttrust.ErrCandidatePinIdentity)
	wrong = *in
	wrong.Expected.Workspace[0] ^= 1
	reject(&wrong, ws, b, nexttrust.ErrCandidatePinIdentity)
	wrong = *in
	wrong.Identity = readerPair.Identity
	reject(&wrong, ws, b, artifact.ErrAuthority)
	reject(in, rs, b, artifact.ErrAuthority)
	readonly := scaleMemberWriterAccess(t, st, reader, readerPair)
	readonly.Edits = in.Edits
	reject(readonly, rs, b, artifact.ErrAuthority)
	reject(nil, ws, b, artifact.ErrInvalid)
	wrong = *in
	wrong.Witness = &nexttrust.CandidateScaleMemberWriterWitness{}
	reject(&wrong, ws, b, artifact.ErrInvalid)
	wrong = *in
	wrong.Genesis.Statement[0] ^= 1
	reject(&wrong, ws, b, nexttrust.ErrCandidatePinIdentity)
	// New exact current root is required; verified witness cannot
	// substitute stale cached bytes after actual provider damage.
	cmp := routeComparison{s: st}
	anchorPath := historicalFixtureManifestPath(t, st.bindings, promotion.Cut.Anchor)
	cmp.withDamagedRetainedObject(t, anchorPath, false, func() { reject(in, ws, b, nil) })

	pinBefore, e := st.store.Read(ctx)
	if e != nil || pinBefore == nil {
		t.Fatal(e)
	}
	prepare := func(in *nexttrust.CandidateScaleMemberWriterInput) *nexttrust.CandidateMemberCommitPlan {
		t.Helper()
		signs, writes := ws.calls, x.r.publicationCounts()
		m0, b0, _ := x.r.counts()
		out, e := nextrepo.PrepareCandidateScaleMemberCommit(ctx, st.delta(t, x.host), in, ws, b)
		if e != nil || out == nil || ws.calls != signs+1 || writes != x.r.publicationCounts() {
			t.Fatal("actual scale member prepare", e)
		}
		m1, b1, _ := x.r.counts()
		t.Logf("actual positional scale member author %d edits GET%d/%d, one own signer, zero writes", len(in.Edits), m1-m0, b1-b0)
		return out
	}
	first := prepare(in)
	if len(first.Versions) != 2 || len(first.Bundle.Objects) != 3 {
		t.Fatal("first root")
	}
	ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{first.Bundle}, []nexttrust.CandidateFixtureLocator{first.Locator})
	in.Selected = []nexttrust.CandidateFixtureLocator{first.Locator}
	in.Edits = []nexttrust.CandidateMemberEdit{memberWriterReplace(x.f.creation.Version, "updated scale A", []byte("new A"), false), memberWriterDelete(first.Versions[0]), memberWriterCreate("scale D", []byte{0, 0xff, 0x14}, false)}
	wrong = *in
	wrong.Selected = nil
	reject(&wrong, ws, b, nexttrust.ErrCandidateMemberWriterBase)
	wrong = *in
	wrong.Selected = append(slices.Clone(in.Selected), first.Locator)
	reject(&wrong, ws, b, nexttrust.ErrReference)
	wrong = *in
	wrong.Selected = append(slices.Clone(in.Selected), x.f.creation.Locator)
	reject(&wrong, ws, b, nexttrust.ErrReference)
	small := b
	small.Fixture.Material.MaxRequests = 1
	reject(in, ws, small, nextwire.ErrPayloadBudget)
	small = b
	small.Fixture.Replay.MaxDependencies = 1
	reject(in, ws, small, nextwire.ErrPayloadBudget)
	// Same signed source with omitted descriptor. Global blob available
	// is not enough for the selected trusted own Commit root.
	badBundle := first.Bundle
	badBundle.Objects = slices.Clone(badBundle.Objects[:2])
	_, badLocs, e := nexttrust.BuildCandidateFixtureReader([]nexttrust.CandidateFixtureBundle{badBundle}, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: 3, MaxBytes: 16 << 20})
	if e != nil {
		t.Fatal(e)
	}
	// One actual binding per logical root is required. Offer the
	// alternate root instead of (not alongside) the exact valid one,
	// then restore the independent valid session for the normal path.
	originalBindings := slices.Clone(st.bindings)
	ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{badBundle}, badLocs)
	st.bindings = slices.DeleteFunc(st.bindings, func(v nexttrust.CandidateOCIRootBinding) bool { return v.Locator == first.Locator })
	wrong = *in
	wrong.Selected = badLocs
	reject(&wrong, ws, b, nexttrust.ErrFixtureObjectMissing)
	st.bindings = originalBindings
	second := prepare(in)
	if len(second.Versions) != 3 {
		t.Fatal("second root")
	}
	ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{second.Bundle}, []nexttrust.CandidateFixtureLocator{second.Locator})

	// Authority independently authors the ordinary Cut from the two
	// actual non-authority signed whole Commit roots. Reader's identity
	// independently verifies accepted exact final live material.
	locs := []nexttrust.CandidateFixtureLocator{second.Locator, first.Locator}
	writes := x.r.publicationCounts()
	cut, e := nextrepo.PrepareCandidateScaleOrdinaryCut(ctx, st.delta(t, x.host), initial, st.prior, locs, x.f.device.signer, x.f.budget)
	if e != nil || cut == nil || writes != x.r.publicationCounts() {
		t.Fatal("ordinary authority cut", e)
	}
	ordinaryVerify(t, st, cut, locs)
	want := []nextwire.VersionID{second.Versions[0], first.Versions[1], second.Versions[2]}
	values := [][]byte{[]byte("new A"), []byte("C"), {0, 0xff, 0x14}}
	observed := ordinaryInspect(t, st, want, values)
	if len(observed.Live) != 3 || len(observed.Tombstones) != 1 || observed.Tombstones[0] != second.Versions[1] || observed.Groups != 2 || observed.Generation != 3 {
		t.Fatal("actual ordinary projection", observed)
	}
	ordinaryCheckSourceIDs(t, observed, locs, []uint64{3, 2})
	public := *initial
	public.Identity = nil
	view := makeHistoricalLateFixtureView(t, st)
	// The existing ordinary same-audience inspector, not the
	// membership-change inspector (which asserts old-key-only history),
	// independently decrypted the exact published grouped page.
	wantGroups := map[nextwire.StatementID][]nexttrust.MultiScaleHistoryEditForTest{
		first.Commit.Statement:  {{Artifact: first.Versions[0].Artifact, Operation: "set"}, {Artifact: first.Versions[1].Artifact, Operation: "set"}},
		second.Commit.Statement: {{Artifact: second.Versions[0].Artifact, Operation: "set"}, {Artifact: second.Versions[1].Artifact, Operation: "delete"}, {Artifact: second.Versions[2].Artifact, Operation: "set"}},
	}
	if len(observed.GroupDetails) != len(wantGroups) {
		t.Fatal("group details")
	}
	for id, g := range observed.GroupDetails {
		if g.Author != writer.id || g.Commit != id || g.EditCount != uint64(len(wantGroups[id])) || !slices.Equal(g.Edits, wantGroups[id]) {
			t.Fatal("actual original author/grouped ordered edits", g)
		}
	}
	readerView, e := nexttrust.InspectOrdinaryScaleRecipientForTest(ctx, view.source, &public, st.prior, reader.id, readerPair.Identity, want, b.Fixture)
	if e != nil || readerView == nil || !slices.Equal(readerView.Live, observed.Live) || !slices.Equal(readerView.Tombstones, observed.Tombstones) || len(readerView.Material) != 3 || readerView.HistorySameAudienceGroups != 2 {
		t.Fatal("separate reader", e)
	}
	for i, v := range readerView.Material {
		if v.Version != want[i] || v.VerifiedBytes != uint64(len(values[i])) || v.Digest != nextwire.Digest(sha256.Sum256(values[i])) {
			t.Fatal("reader material", v)
		}
	}
	pinAfter, e := st.store.Read(ctx)
	if e != nil || pinAfter == nil || pinAfter.Value != pinBefore.Value || pinAfter.LocalGeneration != pinBefore.LocalGeneration {
		t.Fatal("pin moved", e)
	}
	if _, e = st.store.ReadIssuance(ctx); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(e)
	}
}
