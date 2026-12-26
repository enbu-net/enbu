package nexttrust_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestCandidateScaleActualSinglePersonWriterPromotion(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeriesMode(t, true)
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	d, pair := fixtureDeviceSeed(t, 203)
	j, e := nextrepo.PrepareCandidateJoinRequest(ctx, &nexttrust.CandidateJoinAuthority{Genesis: initial.Genesis, Grant: initial.Grant.Owner, RootWire: x.f.bundles[0].Objects[0], GrantWire: x.f.bundles[1].Objects[0], AuthorityCard: x.f.bundles[1].Objects[1]}, d.signer, pair.PublicKey, "scale promoted reader", x.f.budget.Fixture)
	if e != nil {
		t.Fatal(e)
	}
	ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{j.Bundle}, []nexttrust.CandidateFixtureLocator{j.Locator})
	firstIn := *st.newJoin(t, 1)
	firstIn.Approval = nexttrust.CandidateReaderApproval{Join: j.Locator, ExpectedDevice: j.Device, ExpectedNonce: j.Nonce, Name: "scale promoted reader"}
	firstIn.Person = nextwire.PersonID{203}
	first := st.step(t, &firstIn)
	// Add another actual reader, with the target's device and scope unchanged.
	secondIn := st.newJoin(t, 2)
	second := st.step(t, secondIn)
	b := x.f.budget.Fixture
	public := *initial
	public.Identity = nil
	prior := st.prior
	delta := st.delta(t, x.host)
	selected, e := nexttrust.SelectCandidateExistingDevice(ctx, delta, initial, prior, d.id, b)
	if e != nil || selected == nil {
		t.Fatal(e)
	}
	position, e := prior.Value()
	if e != nil {
		t.Fatal(e)
	}
	input := nexttrust.CandidateScaleWriterPromotionInput{Expected: position, Target: *selected}
	before, e := nexttrust.InspectScalePromotionRoleForTest(ctx, delta, &public, prior, d.id, pair.Identity, b)
	if e != nil || before == nil || before.Selection != input.Target || !slices.Equal(before.Rights, []nextwire.RosterRight{nextwire.ReadRight}) || before.Generation != 3 {
		t.Fatal(before, e)
	}
	materialBefore, e := nexttrust.InspectMultiScaleRecipientForTest(ctx, delta, &public, prior, d.id, pair.Identity, []nextwire.VersionID{x.f.creation.Version}, b)
	if e != nil || materialBefore == nil || len(materialBefore.Material) != 1 {
		t.Fatal(e)
	}
	pinBefore, e := st.store.Read(ctx)
	if e != nil || pinBefore == nil {
		t.Fatal(e)
	}
	writes := x.r.publicationCounts()
	if got, e := nextrepo.PrepareCandidateScaleWriterPromotion(ctx, delta, initial, prior, nil, x.f.device.signer, x.f.budget); got != nil || e == nil || writes != x.r.publicationCounts() {
		t.Fatal("nil input accepted", e)
	}
	reject := func(in nexttrust.CandidateScaleWriterPromotionInput) {
		t.Helper()
		got, e := nextrepo.PrepareCandidateScaleWriterPromotion(ctx, delta, initial, prior, &in, x.f.device.signer, x.f.budget)
		if got != nil || e == nil || x.r.publicationCounts() != writes {
			t.Fatal("invalid target accepted", e)
		}
	}
	wrong := input
	wrong.Target.Person = nextwire.PersonID{204}
	reject(wrong)
	wrong = input
	wrong.Target.Slot++
	reject(wrong)
	wrong = input
	wrong.Target.Approval[0] ^= 1
	reject(wrong)
	wrong = input
	wrong.Target.Device = x.f.device.id
	reject(wrong)
	wrong = input
	wrong.Expected.Anchor = first.Cut.Anchor.Owner
	reject(wrong)
	m0, b0, _ := x.r.counts()
	plan, e := nextrepo.PrepareCandidateScaleWriterPromotion(ctx, delta, initial, prior, &input, x.f.device.signer, x.f.budget)
	if e != nil || plan == nil || len(plan.Bundles[0].Objects) != 3 || writes != x.r.publicationCounts() {
		t.Fatal("prepare", e)
	}
	if len(second.Bundles[1].Objects) != len(plan.Bundles[1].Objects) {
		t.Fatal("unexpected history or material objects")
	}
	ordinaryCheckCiphertext(t, plan, second.Bundles[1].Objects[1:])
	m1, b1, _ := x.r.counts()
	t.Logf("scale single-device writer promotion author GET%d/%d, new control3", m1-m0, b1-b0)
	partial, _ := ordinaryPlanReader(t, st, plan, 1)
	if got, e := nexttrust.VerifyCandidatePublishedScaleWriterPromotion(ctx, partial, initial, prior, &input, &plan.Cut, b); got != nil || e == nil {
		t.Fatal("unpublished data accepted", e)
	}
	bad, e := nexttrust.IncorrectOrdinaryHorizonForTest(ctx, delta, initial, prior, plan, x.f.device.signer, x.f.budget)
	if e != nil || bad == nil {
		t.Fatal("bad signed horizon fixture", e)
	}
	badReader, _ := ordinaryPlanReader(t, st, bad, len(bad.Bundles))
	if got, e := nexttrust.VerifyCandidatePublishedScaleWriterPromotion(ctx, badReader, initial, prior, &input, &bad.Cut, b); got != nil || e == nil {
		t.Fatal("wrong signed horizon accepted", e)
	}
	// A genuinely signed, physically published promotion of the other
	// reader is not evidence for the exact selected target's promotion.
	alternateSelection, e := nexttrust.SelectCandidateExistingDevice(ctx, delta, initial, prior, secondIn.Approval.ExpectedDevice, b)
	if e != nil || alternateSelection == nil {
		t.Fatal(e)
	}
	alternateInput := nexttrust.CandidateScaleWriterPromotionInput{Expected: position, Target: *alternateSelection}
	alternate, e := nextrepo.PrepareCandidateScaleWriterPromotion(ctx, delta, initial, prior, &alternateInput, x.f.device.signer, x.f.budget)
	if e != nil || alternate == nil {
		t.Fatal("alternate actual promotion", e)
	}
	alternateReader, _ := ordinaryPlanReader(t, st, alternate, len(alternate.Bundles))
	if got, e := nexttrust.VerifyCandidatePublishedScaleWriterPromotion(ctx, alternateReader, initial, prior, &input, &alternate.Cut, b); got != nil || e == nil {
		t.Fatal("other target's signed promotion accepted", e)
	}
	full, retained := ordinaryPlanReader(t, st, plan, len(plan.Bundles))
	m0, b0, _ = x.r.counts()
	afterProof, e := nexttrust.VerifyCandidatePublishedScaleWriterPromotion(ctx, full, initial, prior, &input, &plan.Cut, b)
	if e != nil || afterProof == nil {
		t.Fatal("independent verify", e)
	}
	m1, b1, _ = x.r.counts()
	t.Logf("scale single-device writer promotion independent GET%d/%d", m1-m0, b1-b0)
	value, e := afterProof.Value()
	if e != nil || value.Sequence != position.Sequence+1 || value.Anchor != plan.Cut.Anchor.Owner {
		t.Fatal(value, e)
	}
	st.prior = afterProof
	st.appendCut(t, plan, retained)
	writes = x.r.publicationCounts()
	after, e := nexttrust.InspectScalePromotionRoleForTest(ctx, full, &public, afterProof, d.id, pair.Identity, b)
	if e != nil || after == nil || !slices.Equal(after.Rights, []nextwire.RosterRight{nextwire.ReadRight, nextwire.WriteRight}) || after.Selection.Approval == before.Selection.Approval || after.Selection.Person != before.Selection.Person || after.Selection.Device != before.Selection.Device || after.Selection.Slot != before.Selection.Slot || after.Generation != before.Generation || after.Horizon != before.Horizon || !slices.Equal(after.Path, before.Path) {
		t.Fatal("recipient role", after, e)
	}
	materialAfter, e := nexttrust.InspectMultiScaleRecipientForTest(ctx, full, &public, afterProof, d.id, pair.Identity, []nextwire.VersionID{x.f.creation.Version}, b)
	if e != nil || materialAfter == nil || !slices.Equal(materialAfter.Live, materialBefore.Live) || !slices.Equal(materialAfter.Material, materialBefore.Material) || materialAfter.HistoryPageDenied != materialBefore.HistoryPageDenied {
		t.Fatal("recipient preserved material", e)
	}
	// Exact retained ciphertext bytes remain present in the newly owned
	// Snapshot; publication and selection do not mutate local pin.
	if len(x.f.creation.Bundle.Objects) < 3 {
		t.Fatal("fixture did not retain chunk material")
	}
	for _, raw := range x.f.creation.Bundle.Objects[2:] {
		if !slices.ContainsFunc(plan.Bundles[1].Objects, func(v []byte) bool { return bytes.Equal(raw, v) }) {
			t.Fatal("retained chunk absent")
		}
	}
	input.Expected = value
	input.Target = after.Selection
	if got, e := nextrepo.PrepareCandidateScaleWriterPromotion(ctx, full, initial, afterProof, &input, x.f.device.signer, x.f.budget); got != nil || e == nil {
		t.Fatal("already writer accepted", e)
	}
	pinAfter, e := st.store.Read(ctx)
	if e != nil || pinAfter == nil || pinAfter.Value != pinBefore.Value || pinAfter.LocalGeneration != pinBefore.LocalGeneration || writes != x.r.publicationCounts() {
		t.Fatal("pin/write changed", e)
	}
	if _, e = st.store.ReadIssuance(ctx); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(e)
	}
	// Same-person second device is genuinely admitted (not a forged
	// multi-device card). Single-device promotion refuses the exact
	// still-read-only person with two devices and remains proof-only.
	other, e := nexttrust.SelectCandidateExistingDevice(ctx, full, initial, afterProof, secondIn.Approval.ExpectedDevice, b)
	if e != nil || other == nil {
		t.Fatal(e)
	}
	newJoin := st.newJoin(t, 3)
	same := nexttrust.NewCandidateScaleDeviceAdmissionInput(&newJoin.Approval, *other, nil)
	two, e := nextrepo.PrepareCandidateScaleDeviceAdmission(ctx, st.delta(t, x.host), initial, afterProof, same, x.f.device.signer, x.f.budget)
	if e != nil || two == nil {
		t.Fatal("actual second device", e)
	}
	twoReader, twoRetained := ordinaryPlanReader(t, st, two, len(two.Bundles))
	_, twoProof, e := nexttrust.VerifyCandidatePublishedScaleDeviceAdmission(ctx, twoReader, initial, afterProof, same, &two.Cut, b)
	if e != nil || twoProof == nil {
		t.Fatal("actual second device readback", e)
	}
	st.prior = twoProof
	st.appendCut(t, two, twoRetained)
	twoPosition, e := twoProof.Value()
	if e != nil {
		t.Fatal(e)
	}
	writes = x.r.publicationCounts()
	for _, device := range []nextwire.DeviceID{other.Device, newJoin.Approval.ExpectedDevice} {
		chosen, e := nexttrust.SelectCandidateExistingDevice(ctx, twoReader, initial, twoProof, device, b)
		if e != nil || chosen == nil {
			t.Fatal(e)
		}
		bad := nexttrust.CandidateScaleWriterPromotionInput{Expected: twoPosition, Target: *chosen}
		if got, e := nextrepo.PrepareCandidateScaleWriterPromotion(ctx, twoReader, initial, twoProof, &bad, x.f.device.signer, x.f.budget); got != nil || e == nil || writes != x.r.publicationCounts() {
			t.Fatal("multi-device promotion accepted", e)
		}
	}

}
