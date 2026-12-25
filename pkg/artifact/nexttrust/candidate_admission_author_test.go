package nexttrust_test

import (
	"bytes"
	"crypto/sha512"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type authoredAdmissionFixture struct {
	first       actualCutAuthorFixture
	participant testDevice
	join        *nexttrust.CandidateJoinPlan
	request     nexttrust.CandidateReaderAdmissionInput
	bundles     []nexttrust.CandidateFixtureBundle
	source      *nexttrust.CandidateFixtureReader
	input       nexttrust.CandidateAuthoredAdmissionInput
}

func buildAuthoredAdmission(t *testing.T, blob bool) *authoredAdmissionFixture {
	t.Helper()
	f := buildActualCutAuthor(t, blob)
	ctx := t.Context()
	initial := &f.input.Initial
	b := f.budget.Fixture
	root, err := f.source.Get(ctx, &initial.Root, initial.Genesis.Object, b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := f.source.Get(ctx, &initial.Grant, initial.Grant.Owner.Object, b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	card, err := f.source.Get(ctx, &initial.Grant, nextwire.ObjectID(initial.Device), b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	participant, pair := fixtureDeviceSeed(t, 3)
	authority := &nexttrust.CandidateJoinAuthority{Genesis: initial.Genesis, Grant: initial.Grant.Owner, RootWire: root, GrantWire: grant, AuthorityCard: card}
	join, err := nextrepo.PrepareCandidateJoinRequest(ctx, authority, participant.signer, pair.PublicKey, "synthetic requester", b)
	if err != nil || join.Device != participant.id {
		t.Fatal(err)
	}
	j, err := nextwire.DecodeJoinRequest(join.Bundle.Objects[0], b.MaxRecordBytes)
	if err != nil || j.Ref != join.Ref || j.Request.Nonce != join.Nonce || bytes.Contains(j.Request.Name, []byte("synthetic requester")) {
		t.Fatal(err)
	}
	if err := nextwire.VerifyStatementSignature(nextwire.JoinStatement, j.Body, j.Signature, &j.Request.Card, b.MaxRecordBytes); err != nil {
		t.Fatal(err)
	}
	request := nexttrust.CandidateReaderAdmissionInput{First: f.input, Approval: nexttrust.CandidateReaderApproval{Join: join.Locator, ExpectedDevice: join.Device, ExpectedNonce: join.Nonce, Name: "approved reader"}}
	bundles := append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), join.Bundle)
	source, _, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 7, MaxObjects: 128, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return &authoredAdmissionFixture{first: f, participant: participant, join: join, request: request, bundles: bundles, source: source, input: nexttrust.CandidateAuthoredAdmissionInput{Request: request, ParticipantIdentity: pair.Identity}}
}
func TestCandidateActualAuthoredReaderAdmissionLocalOCI(t *testing.T) {
	t.Parallel()
	f := buildAuthoredAdmission(t, true)
	ctx := t.Context()
	plan, err := nextrepo.PrepareCandidateReaderAdmission(ctx, f.source, &f.request, f.first.device.signer, f.first.budget)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Generation != 2 || plan.Join != f.join.Ref || plan.Participant != f.join.Device {
		t.Fatal(plan.Generation)
	}
	f.input.Cut = plan.Cut
	for i, raw := range f.first.creation.Bundle.Objects[2:] {
		if !bytes.Equal(raw, plan.Bundles[1].Objects[3+i]) {
			t.Fatal("old material ciphertext changed")
		}
	}
	bundles := append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), plan.Bundles...)
	source, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 10, MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	got, err := nexttrust.CheckCandidateAuthoredAdmission(ctx, source, &f.input, f.first.budget.Fixture)
	checkActualAuthoredAdmission(t, f, got, err)
	// Actual immutable join request is in the data repository. Publish
	// it first, then owned Snapshot/Coverage and signed permanent Anchor.
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	pb := publicationBudget(10, nextfixtureoci.ReuseUploadedBlobInOperation)
	base, err := pub.Publish(ctx, bundles[:7], locs[:7], pb)
	if err != nil {
		t.Fatal(err)
	}
	next, err := pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{bundles[8], bundles[9], bundles[7]}, []nexttrust.CandidateFixtureLocator{locs[8], locs[9], locs[7]}, pb)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, append(base.Bindings, next.Bindings...), pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	got, err = nexttrust.CheckCandidateAuthoredAdmission(ctx, reader, &f.input, f.first.budget.Fixture)
	checkActualAuthoredAdmission(t, f, got, err)
	c := r.publicationCounts()
	m, n, other := r.counts()
	if other != 0 {
		t.Fatal(other)
	}
	t.Logf("actual signed join and reader admission (generation 1→2, %d material bytes): HEAD=%d POST=%d blobPUT=%d manifestPUT=%d GET manifest=%d blob=%d", len(f.first.data), c.heads, c.posts, c.blobPuts, c.manifestPuts, m, n)
	if err := nexttrust.CandidateReaderCommitAuthorizationForTest(ctx, reader, &f.input, f.participant.signer, f.first.budget.Fixture); !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal("valid reader signature got write authority", err)
	}
}
func checkActualAuthoredAdmission(t *testing.T, f *authoredAdmissionFixture, got *nexttrust.CandidateAuthoredAdmissionObservation, err error) {
	t.Helper()
	if err != nil || got == nil || got.Join != f.join.Ref || !got.ReaderOnly || !got.OldAudienceHistory || !got.NewAudienceHistoryDenied {
		t.Fatal(got, err)
	}
	a := got.Admission
	if a == nil || a.OldGeneration != 1 || a.NewGeneration != 2 || !a.KeySeparated || !a.RootSecretChanged || a.CheckedSuccessor != f.input.Cut.Anchor.Owner ||
		len(a.SelectedParticipantMaterial) != 1 || a.SelectedParticipantMaterial[0].Digest != artifact.Digest(sha512.Sum384(f.first.data)) ||
		a.SelectedParticipantMaterial[0].Version != f.first.creation.Version {
		t.Fatal(a)
	}
}
func TestCandidateActualAdmissionRandomBothFencePositions(t *testing.T) {
	t.Parallel()
	f := buildAuthoredAdmission(t, false)
	ctx := t.Context()
	for _, before := range []bool{true, false} {
		plan, err := nexttrust.CandidateAdmissionRandomFenceForTest(ctx, f.source, &f.request, f.first.device.signer, f.first.budget, before)
		if err != nil {
			t.Fatal(before, err)
		}
		bundles := append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), plan.Bundles...)
		source, _, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 10, MaxObjects: 128, MaxBytes: 32 << 20})
		if err != nil {
			t.Fatal(err)
		}
		f.input.Cut = plan.Cut
		got, err := nexttrust.CheckCandidateAuthoredAdmission(ctx, source, &f.input, f.first.budget.Fixture)
		checkActualAuthoredAdmission(t, f, got, err)
		if got.FirstFenceChanged != before {
			t.Fatal(before, got.FirstFenceChanged)
		}
	}
}
func TestCandidateAuthoredAdmissionRequiresExplicitExactApproval(t *testing.T) {
	t.Parallel()
	f := buildAuthoredAdmission(t, false)
	ctx := t.Context()
	bad := f.request
	bad.Approval.ExpectedNonce[0] ^= 1
	if got, err := nextrepo.PrepareCandidateReaderAdmission(ctx, f.source, &bad, f.first.device.signer, f.first.budget); got != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(got, err)
	}
	bad = f.request
	bad.Approval.ExpectedDevice[0] ^= 1
	if got, err := nextrepo.PrepareCandidateReaderAdmission(ctx, f.source, &bad, f.first.device.signer, f.first.budget); got != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(got, err)
	}
	if got, err := nextrepo.PrepareCandidateReaderAdmission(ctx, f.source, &f.request, f.participant.signer, f.first.budget); got != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(got, err)
	}
}

func TestCandidateAuthoredAdmissionWrongSignedFenceRejects(t *testing.T) {
	t.Parallel()
	f := buildAuthoredAdmission(t, false)
	ctx := t.Context()
	valid, err := nextrepo.PrepareCandidateReaderAdmission(ctx, f.source, &f.request, f.first.device.signer, f.first.budget)
	if err != nil {
		t.Fatal(err)
	}
	f.input.Cut = valid.Cut
	all := append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), valid.Bundles...)
	source, _, err := nexttrust.BuildCandidateFixtureReader(all, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 10, MaxObjects: 128, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	bad, err := nexttrust.CandidateWrongAdmissionFenceForTest(ctx, source, &f.input, valid, f.first.device.signer, f.first.budget.Fixture)
	if err != nil || bad.Cut.Anchor.Owner == valid.Cut.Anchor.Owner {
		t.Fatal(err)
	}
	all = append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), bad.Bundles...)
	source, _, err = nexttrust.BuildCandidateFixtureReader(all, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 10, MaxObjects: 128, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	f.input.Cut = bad.Cut
	if got, err := nexttrust.CheckCandidateAuthoredAdmission(ctx, source, &f.input, f.first.budget.Fixture); got != nil || err == nil {
		t.Fatal(got, err)
	}
}
